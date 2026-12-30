// Package mcp is a small Model Context Protocol client for servers that run as
// a child process and speak newline-delimited JSON-RPC over stdio.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	protocolVersion = "2025-06-18"
	maxMessageBytes = 32 << 20
	startTimeout    = 20 * time.Second
	stopTimeout     = 2 * time.Second
)

// ErrClosed reports a call to a server that has exited or was closed.
var ErrClosed = errors.New("the tool server is not running")

// Client is one running server. Its methods are safe for concurrent use.
type Client struct {
	command *exec.Cmd
	input   io.WriteCloser
	done    chan struct{} // closed once the server's output ends

	write   sync.Mutex
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan response
	failure error
}

type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Result is what a tool call returned.
type Result struct {
	Text    string
	IsError bool // the tool ran and reported a failure
}

// Start launches command and completes the protocol handshake.
func Start(ctx context.Context, command *exec.Cmd, name, version string) (*Client, error) {
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start tool server: %w", err)
	}
	client := &Client{command: command, input: input, done: make(chan struct{}), pending: make(map[int64]chan response)}
	go client.read(output)

	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	_, err = client.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": name, "version": version},
	})
	if err == nil {
		err = client.send(request{JSONRPC: "2.0", Method: "notifications/initialized"})
	}
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("connect to tool server: %w", err)
	}
	return client, nil
}

// CallTool runs one tool and joins the text parts of its answer.
func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (Result, error) {
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return Result{}, err
	}
	var answer struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return Result{}, fmt.Errorf("read %s result: %w", name, err)
	}
	var texts []string
	for _, part := range answer.Content {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return Result{Text: strings.Join(texts, "\n"), IsError: answer.IsError}, nil
}

// Alive reports whether the server is still running.
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Close stops the server, first by closing its input.
func (c *Client) Close() {
	c.fail(ErrClosed)
	_ = c.input.Close()
	select {
	case <-c.done:
	case <-time.After(stopTimeout):
		_ = c.command.Process.Kill()
		<-c.done
	}
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	answer := make(chan response, 1)
	c.mu.Lock()
	if c.failure != nil {
		c.mu.Unlock()
		return nil, c.failure
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	if err := c.send(request{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return nil, err
	}
	select {
	case reply := <-answer:
		if reply.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, reply.Error.Message)
		}
		return reply.Result, nil
	case <-c.done:
		return nil, ErrClosed
	case <-ctx.Done():
		_ = c.send(request{JSONRPC: "2.0", Method: "notifications/cancelled", Params: map[string]any{"requestId": id}})
		return nil, ctx.Err()
	}
}

func (c *Client) send(message request) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	c.write.Lock()
	defer c.write.Unlock()
	if _, err := c.input.Write(append(data, '\n')); err != nil {
		return ErrClosed
	}
	return nil
}

// read delivers answers until the server's output ends, then reaps it.
// Notifications and requests from the server are ignored: this client offers
// it no capabilities.
func (c *Client) read(output io.Reader) {
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 64<<10), maxMessageBytes)
	for scanner.Scan() {
		var message struct {
			ID     *int64 `json:"id"`
			Method string `json:"method"`
			response
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || message.ID == nil || message.Method != "" {
			continue
		}
		c.mu.Lock()
		answer := c.pending[*message.ID]
		c.mu.Unlock()
		if answer != nil {
			select {
			case answer <- message.response:
			default: // a duplicate answer
			}
		}
	}
	if scanner.Err() != nil {
		_ = c.command.Process.Kill() // an oversized message cannot be skipped
	}
	c.fail(ErrClosed)
	_ = c.command.Wait()
	close(c.done)
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure == nil {
		c.failure = err
	}
}
