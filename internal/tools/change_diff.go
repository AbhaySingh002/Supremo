package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxVisibleDiffBytes = 64 << 10

// fileChange captures only regular UTF-8-ish text files. It is presentation
// data for the interactive UI, never an input to a tool or approval decision.
type fileChange struct {
	beforePath string
	afterPath  string
	beforeName string
	afterName  string
	before     []byte
	beforeOK   bool
}

func captureFileChange(ctx context.Context, desc ToolDescriptor, input any) fileChange {
	if inputValue(input, "old_path") != "" && inputValue(input, "new_path") != "" {
		return fileChangeForPaths(ctx, inputValue(input, "old_path"), inputValue(input, "new_path"))
	}
	if desc.SideEffect == ToolSideEffectWorkspace {
		path := inputValue(input, "path")
		return fileChangeForPaths(ctx, path, path)
	}
	return fileChange{}
}

func fileChangeForPaths(ctx context.Context, beforePath, afterPath string) fileChange {
	if beforePath == "" || afterPath == "" {
		return fileChange{}
	}
	beforeAbs, err := ValidateAndResolvePath(ctx, beforePath)
	if err != nil {
		return fileChange{}
	}
	afterAbs, err := ValidateAndResolvePath(ctx, afterPath)
	if err != nil {
		return fileChange{}
	}
	before, ok := readDiffText(beforeAbs)
	return fileChange{
		beforePath: beforeAbs, afterPath: afterAbs,
		beforeName: workspaceDiffPath(ctx, beforeAbs), afterName: workspaceDiffPath(ctx, afterAbs),
		before: before, beforeOK: ok,
	}
}

func readDiffText(path string) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxVisibleDiffBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return nil, false
	}
	return data, true
}

func (c fileChange) diff(completed bool) string {
	if !completed || c.afterPath == "" {
		return ""
	}
	after, afterOK := readDiffText(c.afterPath)
	if !c.beforeOK && !afterOK {
		return ""
	}
	if c.beforeOK && afterOK && bytes.Equal(c.before, after) && c.beforePath == c.afterPath {
		return ""
	}
	return unifiedTextDiff(c.beforeName, c.afterName, c.before, after, c.beforeOK, afterOK)
}

func CompactFileDiff(path string, before, after []byte) (diff string, ranges []string, truncated bool) {
	diff = unifiedTextDiff(path, path, before, after, true, true)
	const maxDiff = 8 << 10
	if len(diff) > maxDiff {
		diff = diff[:maxDiff] + "\n… diff truncated"
		truncated = true
	}
	oldLines, newLines := splitDiffLines(string(before)), splitDiffLines(string(after))
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	if prefix < len(oldLines) || prefix < len(newLines) {
		end := prefix + 1
		if len(newLines) > len(oldLines) {
			end = prefix + 1 + (len(newLines) - len(oldLines))
		}
		ranges = []string{fmt.Sprintf("%d-%d", prefix+1, end)}
	}
	return diff, ranges, truncated
}

func unifiedTextDiff(beforePath, afterPath string, before, after []byte, beforeOK, afterOK bool) string {
	beforeName := "/dev/null"
	if beforeOK {
		beforeName = "a/" + beforePath
	}
	afterName := "/dev/null"
	if afterOK {
		afterName = "b/" + afterPath
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", beforeName, afterName)
	writeHunks(&out, lineEdits(splitDiffLines(string(before)), splitDiffLines(string(after))))
	return strings.TrimSuffix(out.String(), "\n")
}

// lineEdit is one line of a comparison: kept (' '), removed, or added.
type lineEdit struct {
	sign byte
	text string
}

// maxDiffCells bounds the comparison table. shortcut: a larger change is shown
// as one block; use a linear-space diff if that turns out to be common.
const maxDiffCells = 1 << 20

// lineEdits finds the longest common lines of two texts.
func lineEdits(before, after []string) []lineEdit {
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && suffix < len(after)-prefix && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	a, b := before[prefix:len(before)-suffix], after[prefix:len(after)-suffix]
	width := len(b) + 1
	var common []int32 // common[i*width+j]: shared lines of a[i:] and b[j:]
	if (len(a)+1)*width <= maxDiffCells {
		common = make([]int32, (len(a)+1)*width)
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					common[i*width+j] = common[(i+1)*width+j+1] + 1
				} else {
					common[i*width+j] = max(common[(i+1)*width+j], common[i*width+j+1])
				}
			}
		}
	}
	var edits []lineEdit
	for _, line := range before[:prefix] {
		edits = append(edits, lineEdit{' ', line})
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case common != nil && i < len(a) && j < len(b) && a[i] == b[j]:
			edits = append(edits, lineEdit{' ', a[i]})
			i, j = i+1, j+1
		case i < len(a) && (common == nil || j == len(b) || common[(i+1)*width+j] >= common[i*width+j+1]):
			edits = append(edits, lineEdit{'-', a[i]})
			i++
		default:
			edits = append(edits, lineEdit{'+', b[j]})
			j++
		}
	}
	for _, line := range before[len(before)-suffix:] {
		edits = append(edits, lineEdit{' ', line})
	}
	return edits
}

// diffContext is how many unchanged lines surround a change.
const diffContext = 3

func writeHunks(out *strings.Builder, edits []lineEdit) {
	oldLine, newLine := 1, 1 // of edits[at]
	for at := 0; at < len(edits); {
		first := at
		for first < len(edits) && edits[first].sign == ' ' {
			first++
		}
		if first == len(edits) {
			return
		}
		start := max(at, first-diffContext)
		oldLine, newLine = oldLine+start-at, newLine+start-at
		last := first // the last change that belongs to this hunk
		for i := first; i < len(edits) && i <= last+2*diffContext+1; i++ {
			if edits[i].sign != ' ' {
				last = i
			}
		}
		end := min(len(edits), last+1+diffContext)
		removed, added := 0, 0
		for _, edit := range edits[start:end] {
			if edit.sign != '+' {
				removed++
			}
			if edit.sign != '-' {
				added++
			}
		}
		oldStart, newStart := oldLine, newLine
		if removed == 0 {
			oldStart--
		}
		if added == 0 {
			newStart--
		}
		fmt.Fprintf(out, "@@ -%d,%d +%d,%d @@\n", oldStart, removed, newStart, added)
		for _, edit := range edits[start:end] {
			out.WriteByte(edit.sign)
			out.WriteString(edit.text)
			out.WriteByte('\n')
		}
		at, oldLine, newLine = end, oldLine+removed, newLine+added
	}
}

func splitDiffLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func workspaceDiffPath(ctx context.Context, path string) string {
	if root := Workspace(ctx); root != "" {
		if relative, err := filepath.Rel(root, path); err == nil {
			path = relative
		}
	}
	return filepath.ToSlash(strings.TrimPrefix(path, string(filepath.Separator)))
}
