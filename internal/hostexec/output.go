// Package hostexec runs explicit host commands with bounded output and
// process-tree cancellation. It is shared by backend tools and local UI
// actions without coupling either layer to the other.
package hostexec

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

const (
	MaxOutputBytes   = 1 << 20
	commandWaitDelay = 2 * time.Second
)

type Output struct {
	ExitCode        int
	Stdout          []byte
	Stderr          []byte
	StdoutTruncated bool
	StderrTruncated bool
	TimedOut        bool
	Canceled        bool
}

// limitedBuffer keeps the beginning and the end of long output: the start says
// what ran, and errors are usually at the end.
type limitedBuffer struct {
	head, tail []byte
	total      int
}

const keepBytes = MaxOutputBytes / 2 // of each end

func (b *limitedBuffer) Write(data []byte) (int, error) {
	written := len(data)
	b.total += written
	if room := keepBytes - len(b.head); room > 0 {
		room = min(room, len(data))
		b.head, data = append(b.head, data[:room]...), data[room:]
	}
	b.tail = append(b.tail, data[max(0, len(data)-keepBytes):]...)
	if len(b.tail) > 2*keepBytes { // move seldom, not on every write
		b.tail = append(b.tail[:0], b.tail[len(b.tail)-keepBytes:]...)
	}
	return written, nil
}

func (b *limitedBuffer) truncated() bool { return b.total > MaxOutputBytes }

func (b *limitedBuffer) bytes() []byte {
	if !b.truncated() {
		return append(b.head, b.tail...)
	}
	tail := b.tail[len(b.tail)-keepBytes:]
	if _, rest, ok := bytes.Cut(tail, []byte("\n")); ok {
		tail = rest // start with a whole line
	}
	notice := fmt.Sprintf("\n\n[… %d bytes in the middle left out …]\n\n", b.total-len(b.head)-len(tail))
	return append(append(b.head, notice...), tail...)
}

func Run(ctx context.Context, cmd *exec.Cmd) (Output, error) {
	var stdout, stderr limitedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	prepareCommand(cmd)
	err := cmd.Run()
	cleanupErr := cleanupCommand(cmd)
	output := Output{
		Stdout: stdout.bytes(), Stderr: stderr.bytes(),
		StdoutTruncated: stdout.truncated(), StderrTruncated: stderr.truncated(),
	}
	if ctx.Err() != nil {
		output.TimedOut = ctx.Err() == context.DeadlineExceeded
		output.Canceled = ctx.Err() == context.Canceled
		if output.TimedOut {
			output.ExitCode = -1
		} else {
			output.ExitCode = -2
		}
		return output, nil
	}
	if cleanupErr != nil {
		return output, cleanupErr
	}
	if err == nil {
		return output, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		output.ExitCode = exitErr.ExitCode()
		return output, nil
	}
	return output, err
}
