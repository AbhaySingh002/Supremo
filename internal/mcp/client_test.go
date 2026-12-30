package mcp

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// serve starts a server written as a shell script, after the handshake.
func serve(t *testing.T, script string) (*Client, error) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no shell")
	}
	client, err := Start(context.Background(), exec.Command("sh", "-c", script), "test", "1")
	if client != nil {
		t.Cleanup(client.Close)
	}
	return client, err
}

const hello = `read -r line; echo '{"jsonrpc":"2.0","id":1,"result":{}}'; read -r line; `

func TestCallToolReadsItsOwnAnswer(t *testing.T) {
	client, err := serve(t, hello+`read -r line
echo 'not json'
echo '{"jsonrpc":"2.0","method":"notifications/progress"}'
echo '{"jsonrpc":"2.0","id":2,"method":"ping"}'
echo '{"jsonrpc":"2.0","id":99,"result":{}}'
echo '{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"a"},{"type":"image","data":"x"},{"type":"text","text":"b"}],"isError":true}}'
read -r line; echo '{"jsonrpc":"2.0","id":3,"error":{"code":-1,"message":"no such tool"}}'; cat >/dev/null`)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := client.CallTool(context.Background(), "x", nil); err != nil || got != (Result{Text: "a\nb", IsError: true}) {
		t.Fatalf("result = %+v, %v", got, err)
	}
	if _, err := client.CallTool(context.Background(), "y", nil); err == nil || !strings.Contains(err.Error(), "no such tool") {
		t.Fatalf("error = %v", err)
	}
}

func TestAServerThatStopsNeverHangsACall(t *testing.T) {
	if _, err := serve(t, `exit 1`); err == nil {
		t.Fatal("a server that exits at once was accepted")
	}
	client, err := serve(t, hello+`read -r line; exit 0`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CallTool(context.Background(), "x", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("error = %v", err)
	}
	if client.Alive() {
		t.Fatal("the server is reported as running")
	}
}

func TestCancelledCallReturnsAtOnce(t *testing.T) {
	client, err := serve(t, hello+`cat >/dev/null`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := client.CallTool(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	if !client.Alive() {
		t.Fatal("cancelling a call must not stop the server")
	}
}
