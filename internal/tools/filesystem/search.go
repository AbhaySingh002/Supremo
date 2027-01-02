package filesystem

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

const (
	searchMaxFileBytes = 2 << 20
	searchMaxLineChars = 300
	searchDefaultLimit = 100
	searchMaxLimit     = 500
	searchMaxFiles     = 50_000
)

// skippedSearchDirs are never searched when the workspace is not a git
// repository (in a repository, .gitignore decides).
var skippedSearchDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "venv": true, "__pycache__": true,
	"dist": true, "build": true, "target": true, ".next": true, ".supremo": true, ".supremo-dev": true,
}

// Grep searches file contents with a regular expression.
type Grep struct{}

func (*Grep) Name() string                      { return "grep" }
func (*Grep) Capabilities() tools.CapabilitySet { return tools.CapabilityReadWorkspace }
func (*Glob) Capabilities() tools.CapabilitySet { return tools.CapabilityReadWorkspace }
func (*Glob) Name() string                      { return "glob" }

func (*Grep) Description() string {
	return "Search file contents in the workspace with a regular expression (Go RE2 syntax) and get matching lines as path:line:text. " +
		"Use it instead of shell grep or rg: it is read-only, needs no approval, runs in parallel, and respects .gitignore. " +
		"Narrow with path (a directory or file) and glob (for example *.go or internal/**/*_test.go); use output_mode files_with_matches to list files, or count for totals. " +
		"The first line always gives the complete totals. A long result is shortened: narrow pattern, path, or glob to see what you need."
}

func (*Grep) Schema() any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern":          map[string]any{"type": "string", "description": "Regular expression to search for (RE2 syntax, e.g. `func\\s+New` or `TODO|FIXME`)"},
			"path":             map[string]any{"type": "string", "description": "Directory or file to search, workspace-relative. Defaults to the workspace root."},
			"glob":             map[string]any{"type": "string", "description": "Only search files matching this glob, e.g. *.go or src/**/*.ts. A pattern without / matches file names at any depth."},
			"case_insensitive": map[string]any{"type": "boolean", "description": "Match without regard to case."},
			"output_mode":      map[string]any{"type": "string", "enum": []string{"content", "files_with_matches", "count"}, "description": "content (default): matching lines; files_with_matches: file paths only; count: matches per file."},
			"context":          map[string]any{"type": "integer", "description": "Lines of context before and after each match in content mode (0-5)."},
			"limit":            map[string]any{"type": "integer", "description": "Maximum results to return (default 100, max 500)."},
			"offset":           map[string]any{"type": "integer", "description": "Skip this many results. Only for reading every result in turn, which is rarely needed."},
		},
		"required": []string{"pattern"},
	}
}

type grepInput struct {
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	Glob            string `json:"glob"`
	CaseInsensitive bool   `json:"case_insensitive"`
	OutputMode      string `json:"output_mode"`
	Context         int    `json:"context"`
	Limit           int    `json:"limit"`
	Offset          int    `json:"offset"`
}

func (*Grep) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var in grepInput
	if err := tools.ParseInput(input, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return recoverableResult("pattern cannot be empty", nil), nil
	}
	expr := in.Pattern
	if in.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return recoverableResult("Invalid regular expression (RE2 syntax; escape literal characters such as ( . * with \\): "+err.Error(), nil), nil
	}
	var nameFilter *regexp.Regexp
	if in.Glob != "" {
		if nameFilter, err = globRegexp(in.Glob); err != nil {
			return recoverableResult("Invalid glob: "+err.Error(), nil), nil
		}
	}
	mode := in.OutputMode
	if mode == "" {
		mode = "content"
	}
	if mode != "content" && mode != "files_with_matches" && mode != "count" {
		return recoverableResult("output_mode must be content, files_with_matches, or count", nil), nil
	}
	limit := clampLimit(in.Limit)
	contextLines := min(max(in.Context, 0), 5)
	root, base, err := searchBase(ctx, in.Path)
	if err != nil {
		return recoverableResult(err.Error(), nil), nil
	}
	files, capped, err := listSearchFiles(ctx, root, base)
	if err != nil {
		return nil, err
	}

	var results []string
	matchedFiles, totalMatches := 0, 0
	for _, rel := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if nameFilter != nil && !matchesGlob(nameFilter, in.Glob, rel) {
			continue
		}
		lines, err := searchFile(filepath.Join(root, filepath.FromSlash(rel)), re, contextLines, mode == "content")
		if err != nil || lines.matches == 0 {
			continue
		}
		matchedFiles++
		totalMatches += lines.matches
		switch mode {
		case "files_with_matches":
			results = append(results, rel)
		case "count":
			results = append(results, fmt.Sprintf("%s:%d", rel, lines.matches))
		default:
			for _, line := range lines.output {
				results = append(results, rel+":"+line)
			}
		}
	}
	page, next := paginate(results, in.Offset, limit)
	summary := fmt.Sprintf("%d matches in %d files", totalMatches, matchedFiles)
	if matchedFiles == 0 {
		summary = "No matches for " + in.Pattern
	}
	data := map[string]any{"results": strings.Join(page, "\n")}
	if next > 0 {
		summary += fmt.Sprintf(" (complete totals); listing results %d-%d of %d, narrow pattern, path, or glob to see specific ones", in.Offset+1, in.Offset+len(page), len(results))
	}
	if capped {
		summary += fmt.Sprintf("; only the first %d files were searched, narrow path or glob", searchMaxFiles)
	}
	return tools.BuildToolResult(true, summary, data), nil
}

type fileMatches struct {
	matches int
	output  []string
}

// searchFile reports matching lines (with optional context) of one text file.
// Binary and oversized files are skipped.
func searchFile(path string, re *regexp.Regexp, contextLines int, collect bool) (fileMatches, error) {
	file, err := os.Open(path)
	if err != nil {
		return fileMatches{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > searchMaxFileBytes {
		return fileMatches{}, err
	}
	reader := bufio.NewReader(file)
	head, _ := reader.Peek(8 << 10)
	if bytes.IndexByte(head, 0) >= 0 {
		return fileMatches{}, nil
	}
	var lines []string
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), searchMaxFileBytes)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	var out fileMatches
	lastEmitted := -1
	for i, line := range lines {
		if !re.MatchString(line) {
			continue
		}
		out.matches++
		if !collect {
			continue
		}
		from := max(i-contextLines, lastEmitted+1)
		if contextLines > 0 && lastEmitted >= 0 && from > lastEmitted+1 {
			out.output = append(out.output, "--")
		}
		for j := from; j <= min(i+contextLines, len(lines)-1); j++ {
			separator := "-"
			if j == i || re.MatchString(lines[j]) {
				separator = ":"
			}
			out.output = append(out.output, fmt.Sprintf("%d%s%s", j+1, separator, clipLine(lines[j])))
			lastEmitted = j
		}
	}
	return out, nil
}

// Glob finds files by path pattern.
type Glob struct{}

func (*Glob) Description() string {
	return "Find files in the workspace by path pattern, newest first, for example **/*.go, internal/**/model*.go, or *.md. " +
		"Use it instead of find or ls when you know part of a file name; it is read-only, needs no approval, runs in parallel, and respects .gitignore. " +
		"A pattern without / matches file names at any depth; ** matches any number of directories. " +
		"The first line always gives the complete number of matches, so one call answers how many; set output_mode to count for the total per folder and file type without the names."
}

func (*Glob) Schema() any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern":     map[string]any{"type": "string", "description": "Glob pattern relative to path, e.g. **/*_test.go or cmd/*/main.go"},
			"path":        map[string]any{"type": "string", "description": "Directory to search, workspace-relative. Defaults to the workspace root."},
			"output_mode": map[string]any{"type": "string", "enum": []string{"files", "count"}, "description": "files (default): paths, newest first; count: totals per folder and file type only."},
			"limit":       map[string]any{"type": "integer", "description": "Maximum files to return (default 100, max 500)."},
			"offset":      map[string]any{"type": "integer", "description": "Skip this many files. Only for listing every name in turn, which is rarely needed."},
		},
		"required": []string{"pattern"},
	}
}

func (*Glob) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var in struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		OutputMode string `json:"output_mode"`
		Limit      int    `json:"limit"`
		Offset     int    `json:"offset"`
	}
	if err := tools.ParseInput(input, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return recoverableResult("pattern cannot be empty", nil), nil
	}
	if in.OutputMode != "" && in.OutputMode != "files" && in.OutputMode != "count" {
		return recoverableResult("output_mode must be files or count", nil), nil
	}
	pattern, err := globRegexp(in.Pattern)
	if err != nil {
		return recoverableResult("Invalid glob: "+err.Error(), nil), nil
	}
	root, base, err := searchBase(ctx, in.Path)
	if err != nil {
		return recoverableResult(err.Error(), nil), nil
	}
	files, capped, err := listSearchFiles(ctx, root, base)
	if err != nil {
		return nil, err
	}
	type found struct {
		path    string
		modTime time.Time
	}
	var matches []found
	for _, rel := range files {
		relToBase := rel
		if base != "" {
			relToBase = strings.TrimPrefix(rel, base+"/")
		}
		if !matchesGlob(pattern, in.Pattern, relToBase) {
			continue
		}
		var modTime time.Time
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			modTime = info.ModTime()
		}
		matches = append(matches, found{path: rel, modTime: modTime})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if !matches[i].modTime.Equal(matches[j].modTime) {
			return matches[i].modTime.After(matches[j].modTime)
		}
		return matches[i].path < matches[j].path
	})
	paths := make([]string, len(matches))
	for i, m := range matches {
		paths[i] = m.path
	}
	summary := fmt.Sprintf("%d files match %s", len(paths), in.Pattern)
	if capped {
		summary += fmt.Sprintf("; only the first %d files were considered, narrow path", searchMaxFiles)
	}
	if in.OutputMode == "count" {
		return tools.BuildToolResult(true, summary, map[string]any{"by_folder": tally(paths, topFolder(base)), "by_type": tally(paths, fileType)}), nil
	}
	page, next := paginate(paths, in.Offset, clampLimit(in.Limit))
	data := map[string]any{"files": strings.Join(page, "\n")}
	if next > 0 {
		summary += fmt.Sprintf(" (complete total); listing %d-%d, newest first, narrow pattern or path to find specific files", in.Offset+1, in.Offset+len(page))
		data["by_folder"] = tally(paths, topFolder(base))
	}
	return tools.BuildToolResult(true, summary, data), nil
}

// tallyGroups bounds how many groups a tally names.
const tallyGroups = 12

// tally counts paths per group, largest first, on one line.
func tally(paths []string, group func(string) string) string {
	counts := make(map[string]int)
	for _, path := range paths {
		counts[group(path)]++
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts, rest := make([]string, 0, tallyGroups+1), 0
	for i, name := range names {
		if i >= tallyGroups {
			rest += counts[name]
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %d", name, counts[name]))
	}
	if rest > 0 {
		parts = append(parts, fmt.Sprintf("other %d", rest))
	}
	return strings.Join(parts, ", ")
}

// topFolder names the folder directly under base that holds a path.
func topFolder(base string) func(string) string {
	return func(path string) string {
		if base != "" {
			path = strings.TrimPrefix(path, base+"/")
		}
		if folder, _, ok := strings.Cut(path, "/"); ok {
			return folder + "/"
		}
		return "(top level)"
	}
}

func fileType(path string) string {
	if extension := filepath.Ext(path); extension != "" && extension != filepath.Base(path) {
		return extension
	}
	return "(no extension)"
}

// searchBase resolves an optional workspace-relative path to the workspace
// root and the base directory (or file) relative to it.
func searchBase(ctx context.Context, path string) (root, base string, err error) {
	target, err := ResolveTarget(ctx, path)
	if err != nil {
		return "", "", fmt.Errorf("invalid path %q", path)
	}
	if _, err := os.Stat(target.AbsPath); err != nil {
		return "", "", fmt.Errorf("path %q does not exist", path)
	}
	base = filepath.ToSlash(target.RelPath)
	if base == "." {
		base = ""
	}
	return target.WorkspaceRoot, base, nil
}

// listSearchFiles returns workspace-relative, slash-separated files under
// base. In a git repository it uses git's own view (tracked plus untracked,
// minus .gitignore); otherwise it walks the tree skipping heavy directories.
func listSearchFiles(ctx context.Context, root, base string) ([]string, bool, error) {
	if files, ok := gitListFiles(ctx, root, base); ok {
		capped := len(files) > searchMaxFiles
		if capped {
			files = files[:searchMaxFiles]
		}
		return files, capped, nil
	}
	start := filepath.Join(root, filepath.FromSlash(base))
	var files []string
	capped := false
	err := filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != start && (skippedSearchDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if len(files) >= searchMaxFiles {
			capped = true
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(root, path)
		if err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		return ctx.Err()
	})
	sort.Strings(files)
	return files, capped, err
}

func gitListFiles(ctx context.Context, root, base string) ([]string, bool) {
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"}
	if base != "" {
		args = append(args, "--", base)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(cmd.Environ(), hostexec.GitEnvironment()...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, 64<<20))
	if err := cmd.Wait(); err != nil || readErr != nil {
		return nil, false
	}
	var files []string
	for _, name := range strings.Split(string(data), "\x00") {
		if name == "" {
			continue
		}
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name))); err == nil && info.Mode().IsRegular() {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	return files, true
}

// globRegexp translates a glob into an anchored regular expression over
// slash-separated paths: ** spans directories, * and ? stay within one path
// segment, and {a,b} is alternation.
func globRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	inGroup := false
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch {
		case c == '*' && i+1 < len(glob) && glob[i+1] == '*':
			i++
			if i+1 < len(glob) && glob[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '{':
			inGroup = true
			b.WriteString("(?:")
		case c == '}' && inGroup:
			inGroup = false
			b.WriteString(")")
		case c == ',' && inGroup:
			b.WriteString("|")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	if inGroup {
		return nil, fmt.Errorf("unclosed { in %q", glob)
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// matchesGlob matches a full relative path, or only the file name when the
// glob has no directory separator.
func matchesGlob(re *regexp.Regexp, glob, rel string) bool {
	if !strings.Contains(glob, "/") {
		return re.MatchString(filepath.Base(rel))
	}
	return re.MatchString(rel)
}

func paginate(items []string, offset, limit int) ([]string, int) {
	offset = max(offset, 0)
	if offset >= len(items) {
		return nil, 0
	}
	end := min(offset+limit, len(items))
	next := 0
	if end < len(items) {
		next = end
	}
	return items[offset:end], next
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return searchDefaultLimit
	}
	return min(limit, searchMaxLimit)
}

func clipLine(line string) string {
	if len(line) <= searchMaxLineChars {
		return line
	}
	cut := searchMaxLineChars
	for cut > 0 && (line[cut]&0xC0) == 0x80 {
		cut--
	}
	return line[:cut] + "…"
}
