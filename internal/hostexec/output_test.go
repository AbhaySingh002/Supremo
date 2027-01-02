package hostexec

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestLongOutputKeepsBothEnds(t *testing.T) {
	for _, size := range []int{0, 1, keepBytes - 1, keepBytes, keepBytes + 1, MaxOutputBytes} {
		var buffer limitedBuffer
		want := bytes.Repeat([]byte("x"), size)
		for rest := want; len(rest) > 0; {
			n := min(4093, len(rest))
			_, _ = buffer.Write(rest[:n])
			rest = rest[n:]
		}
		if got := buffer.bytes(); buffer.truncated() || !bytes.Equal(got, want) {
			t.Fatalf("%d bytes came back as %d", size, len(got))
		}
	}
	for _, chunk := range []int{1, 100, 3 * MaxOutputBytes} {
		var buffer limitedBuffer
		var all strings.Builder
		for line := 0; all.Len() < 3*MaxOutputBytes; line++ {
			fmt.Fprintf(&all, "line %d\n", line)
		}
		all.WriteString("FAIL: the reason")
		for rest := all.String(); rest != ""; {
			n := min(max(chunk, 1000), len(rest))
			if written, err := buffer.Write([]byte(rest[:n])); written != n || err != nil {
				t.Fatalf("wrote %d of %d: %v", written, n, err)
			}
			rest = rest[n:]
		}
		got := string(buffer.bytes())
		if !buffer.truncated() || !strings.HasPrefix(got, "line 0\n") || !strings.HasSuffix(got, "\nFAIL: the reason") || !strings.Contains(got, "bytes in the middle left out …]\n\nline ") {
			t.Fatalf("lost an end: %q … %q", got[:40], got[len(got)-40:])
		}
		if len(got) > MaxOutputBytes+100 {
			t.Fatalf("kept %d bytes", len(got))
		}
	}
}
