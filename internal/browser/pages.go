package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/AbhaySingh002/supremo/internal/mcp"
)

// idleTimeout is how long an unused page keeps its browser running.
const idleTimeout = 10 * time.Minute

// callTimeout is how long one browser action may take.
const callTimeout = 60 * time.Second

// page is one chat's browser: a process of its own, so chats never share
// cookies, forms, or the page they are on.
type page struct {
	mu     sync.Mutex // one action at a time
	client *mcp.Client
	idle   *time.Timer
}

// ErrNoPage reports an action before any page was opened.
var ErrNoPage = errors.New("no page is open yet")

// Call runs one browser tool on the chat's page, starting the browser first
// when open is set.
func (m *Manager) Call(ctx context.Context, chat string, open bool, tool string, arguments map[string]any) (mcp.Result, error) {
	m.mu.Lock()
	current := m.pages[chat]
	if current == nil {
		if !open {
			m.mu.Unlock()
			return mcp.Result{}, ErrNoPage
		}
		if m.pages == nil {
			m.pages = make(map[string]*page)
		}
		current = &page{}
		m.pages[chat] = current
	}
	m.mu.Unlock()

	current.mu.Lock()
	defer current.mu.Unlock()
	if current.client == nil || !current.client.Alive() {
		if !open {
			return mcp.Result{}, ErrNoPage
		}
		status := m.Status()
		if !status.Ready() {
			return mcp.Result{}, errors.New("the browser is turned off")
		}
		command := exec.Command(status.Path, "mcp")
		command.Env, command.Dir = childEnvironment(), os.TempDir()
		client, err := mcp.Start(ctx, command, "supremo", "1")
		if err != nil {
			return mcp.Result{}, fmt.Errorf("start the browser: %w", err)
		}
		current.client = client
	}
	if current.idle != nil {
		current.idle.Stop()
	}
	current.idle = time.AfterFunc(idleTimeout, func() { m.closePage(chat, current) })
	limited, cancel := context.WithTimeout(ctx, m.CallTimeout)
	defer cancel()
	result, err := current.client.CallTool(limited, tool, arguments)
	if limited.Err() != nil {
		// The page is stuck, or was stopped halfway: the next open starts afresh
		// instead of queueing behind it.
		current.client.Close()
		current.client = nil
		if ctx.Err() == nil {
			return mcp.Result{}, fmt.Errorf("the page did not answer within %s, so it was closed", m.CallTimeout)
		}
	}
	return result, err
}

func (m *Manager) closePage(chat string, target *page) {
	m.mu.Lock()
	if m.pages[chat] == target {
		delete(m.pages, chat)
	}
	m.mu.Unlock()
	target.mu.Lock()
	defer target.mu.Unlock()
	if target.idle != nil {
		target.idle.Stop()
	}
	if target.client != nil {
		target.client.Close()
		target.client = nil
	}
}

// CloseAll stops every running browser.
func (m *Manager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	open := m.pages
	m.pages = nil
	m.mu.Unlock()
	for chat, target := range open {
		m.closePage(chat, target)
	}
}
