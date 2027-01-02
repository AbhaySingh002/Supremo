package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
)

// This file decides which reading actions still need the user, because they
// reach private files or send something to a new website, and what "allow for
// this session" covers.

// secretFile recognises files that usually hold passwords or keys.
func secretFile(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	switch name {
	case ".env.example", ".env.sample", ".env.template":
		return false
	case ".env", ".netrc", ".npmrc", ".pypirc", ".git-credentials", "credentials", "credentials.json", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
		return true
	}
	return strings.HasPrefix(name, ".env.") || slices.Contains([]string{".pem", ".key", ".p12", ".pfx"}, filepath.Ext(name))
}

type commandInput struct {
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Directory   string            `json:"directory"`
	Environment map[string]string `json:"environment"`
}

func decodeCommand(input any) (commandInput, error) {
	var command commandInput
	data, err := json.Marshal(input)
	if err == nil {
		err = json.Unmarshal(data, &command)
	}
	return command, err
}

// reachesOut reports whether an action that needs no approval by its kind
// reads a private file or opens a page the user has not seen or allowed. Only
// the model chose such an address, so it could carry a secret away.
func (m *Manager) reachesOut(ctx context.Context, name string, input any) bool {
	switch name {
	case "web_fetch":
		page := pageAddress(inputValue(input, "url"))
		m.mu.Lock()
		defer m.mu.Unlock()
		return page != "" && !m.pages[page]
	case "read_file":
		path, err := ValidateAndResolvePath(ctx, inputValue(input, "path"))
		if err != nil {
			return false // the tool refuses it
		}
		if resolved, err := filepath.EvalSymlinks(path); err == nil && secretFile(resolved) {
			return true
		}
		return secretFile(path)
	case "execute_command":
		command, err := decodeCommand(input)
		if err != nil || !IsReadOnlyCommand(name, input) {
			return false // asks anyway
		}
		root, err := filepath.EvalSymlinks(Workspace(ctx))
		if err != nil {
			return true
		}
		directory := root
		if command.Directory != "" {
			if directory, err = ValidateAndResolvePath(ctx, command.Directory); err != nil {
				return false // the tool refuses it
			}
		}
		for _, path := range hostexec.NamedPaths(command.Command, command.Args, directory) {
			relative, err := filepath.Rel(root, path)
			if err != nil || !filepath.IsLocal(relative) || secretFile(path) {
				return true
			}
		}
	}
	return false
}

// pageAddress normalises an address for comparing; "" when it is not one.
func pageAddress(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	parsed.Fragment = ""
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	return parsed.String()
}

var webAddress = regexp.MustCompile("https?://[^\\s\"'<>`)\\]}]+")

// KnowPages lets web_fetch open the addresses in text that the user wrote or a
// search returned. Text from pages, files, and commands must never come here.
func (m *Manager) KnowPages(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, address := range webAddress.FindAllString(text, -1) {
		m.pages[pageAddress(strings.TrimRight(address, ".,;:!?"))] = true
	}
}

// knowResults remembers the addresses that a search returned.
func (m *Manager) knowResults(data map[string]any) {
	results, _ := data["results"].([]any)
	for _, result := range results {
		if fields, ok := result.(map[string]any); ok {
			address, _ := fields["url"].(string)
			m.KnowPages(address)
		}
	}
}

// Programs whose first word after the name says what they do, so that
// "go test ./a" and "go test ./b" are the same kind of action.
var subcommandPrograms = []string{"go", "cargo", "npm", "pnpm", "yarn", "bun", "git", "make"}

var plainWord = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)

// sessionScope names what "allow for this session" covers for one action: a
// key to remember and the words for the user. It stays as narrow as it can.
func sessionScope(name string, input any) (key, label string) {
	exact := renderToolCall(name, input)
	switch name {
	case "write_file", "replace_in_file", "rename_file":
		return "edits", "Allow file edits for this session"
	case "web_fetch":
		if parsed, err := url.Parse(inputValue(input, "url")); err == nil && parsed.Hostname() != "" {
			return "site " + parsed.Hostname(), "Allow " + parsed.Hostname() + " for this session"
		}
	case "execute_command":
		command, err := decodeCommand(input)
		if err != nil || len(command.Environment) > 0 {
			break
		}
		bin, args, err := hostexec.DecomposeCommand(command.Command, command.Args)
		if err != nil || !slices.Contains(subcommandPrograms, bin) || len(args) == 0 || !plainWord.MatchString(args[0]) {
			break
		}
		words := []string{bin, args[0]}
		if args[0] == "run" {
			if len(args) == 1 || !plainWord.MatchString(args[1]) {
				break // go run ./x: only this one
			}
			words = append(words, args[1])
		}
		kind := strings.Join(words, " ")
		return "command " + command.Directory + "\x00" + kind, fmt.Sprintf("Allow “%s …” for this session", kind)
	}
	if name == "execute_command" {
		return exact, "Allow this exact command for this session"
	}
	return exact, "Allow exactly this for this session"
}
