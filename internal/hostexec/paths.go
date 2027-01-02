package hostexec

import (
	"os"
	"path/filepath"
	"strings"
)

// NamedPaths returns the existing files and folders that a command accepted by
// ValidateReadOnlyCommand names, with links resolved. dir is where it runs.
// shortcut: files reached by walking a folder (grep -r, find | xargs cat) are
// not listed; only an operating system sandbox could hold those.
func NamedPaths(command string, args []string, dir string) []string {
	return scriptPaths(commandScript(command, args), []string{dir})
}

func scriptPaths(script string, dirs []string) []string {
	calls, words, err := readScript(script)
	if err != nil {
		return nil
	}
	var found []string
	for _, call := range calls {
		if bin := call.words[0]; bin == "cd" {
			if len(call.words) == 1 || call.words[1] == "-" {
				call.words = []string{"cd", "~"}
			}
			// Later commands may run in any folder a cd names.
			for _, dir := range dirs {
				dirs = append(dirs, inFolder(dir, call.words[len(call.words)-1]))
			}
		} else if len(call.words) == 3 && call.words[1] == "-c" && (bin == "sh" || bin == "bash" || bin == "zsh") {
			found = append(found, scriptPaths(call.words[2], dirs)...)
			continue
		}
		words = append(words, call.words[1:]...)
	}
	for _, word := range words {
		candidates := []string{word}
		if strings.HasPrefix(word, "-") { // --file=/x and -f/x
			if _, value, ok := strings.Cut(word, "="); ok {
				candidates = append(candidates, value)
			}
			if i := strings.IndexAny(word, "/~"); i > 0 {
				candidates = append(candidates, word[i:])
			}
			if len(word) > 2 {
				candidates = append(candidates, word[2:])
			}
		}
		for _, candidate := range candidates {
			for _, dir := range dirs {
				path := inFolder(dir, candidate)
				matches := []string{path}
				if strings.ContainsAny(candidate, "*?[") {
					matches, _ = filepath.Glob(path)
				}
				for _, match := range matches {
					if resolved, err := filepath.EvalSymlinks(match); err == nil {
						found = append(found, resolved)
					}
				}
			}
		}
	}
	return found
}

func inFolder(dir, path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
