package agent

import (
	"context"
	"sync"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
)

// TurnRequest is one primary next-turn unit of work.
type TurnRequest struct {
	Session *Session
	Message models.Message
	Config  turnConfig
	ctx     context.Context
	done    chan TurnResult
}

// TurnResult is delivered to the TurnRequest that started the Turn.
type TurnResult struct {
	Text    string
	Blocked bool
	Err     error
}

type turnConfig struct {
	makeRequest func() ContextRequest
	stream      bool
	taskID      string
	continuing  bool // the step before hit the length limit in the middle of its answer
}

// Inbox holds pending next-turn and next-step work.
type Inbox struct {
	mu       sync.Mutex
	nextTurn []*TurnRequest
	nextStep []models.Message

	// What the user adds during a turn. It is accepted only while the turn is
	// sure to read it; until then the sender keeps it.
	fromUser  []models.Message
	accepting bool
}

func newTurnRequest(session *Session, msg models.Message, cfg turnConfig) *TurnRequest {
	return &TurnRequest{Session: session, Message: msg, Config: cfg, done: make(chan TurnResult, 1)}
}

func (r *TurnRequest) complete(result TurnResult) {
	if r == nil || r.done == nil {
		return
	}
	select {
	case r.done <- result:
	default:
	}
}

func (r *TurnRequest) wait() TurnResult {
	if r == nil || r.done == nil {
		return TurnResult{}
	}
	return <-r.done
}

func (in *Inbox) EnqueueTurn(req *TurnRequest) {
	in.mu.Lock()
	in.nextTurn = append(in.nextTurn, req)
	in.mu.Unlock()
}

func (in *Inbox) StageNextStep(message models.Message) {
	in.mu.Lock()
	in.nextStep = append(in.nextStep, message)
	in.mu.Unlock()
}

func (in *Inbox) ClaimTurn() *TurnRequest {
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.nextTurn) == 0 {
		return nil
	}
	req := in.nextTurn[0]
	in.nextTurn = in.nextTurn[1:]
	return req
}

func (in *Inbox) ClaimNextStep() []models.Message {
	in.mu.Lock()
	defer in.mu.Unlock()
	msgs := in.nextStep
	in.nextStep = nil
	return msgs
}

func (in *Inbox) HasNextStep() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.nextStep) > 0
}

// Offer hands a user's message to the running turn. It reports false when no
// turn will read it.
func (in *Inbox) Offer(message models.Message) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.accepting {
		in.fromUser = append(in.fromUser, message)
	}
	return in.accepting
}

// Withdraw takes back the newest offered message with this text. It reports
// false when the turn has already read it.
func (in *Inbox) Withdraw(text string) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	for i := len(in.fromUser) - 1; i >= 0; i-- {
		if in.fromUser[i].Content == text {
			in.fromUser = append(in.fromUser[:i:i], in.fromUser[i+1:]...)
			return true
		}
	}
	return false
}

// accept opens the inbox for the user's messages, or closes it and forgets
// what nobody will read.
func (in *Inbox) accept(open bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.accepting, in.fromUser = open, nil
}

// claimFromUser returns what the user has added since the last step.
func (in *Inbox) claimFromUser() []models.Message {
	in.mu.Lock()
	defer in.mu.Unlock()
	messages := in.fromUser
	in.fromUser = nil
	return messages
}

// finish closes the inbox when nothing is waiting, in one step with the check,
// so that a message cannot arrive in between and be lost.
func (in *Inbox) finish() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.nextStep) > 0 || len(in.fromUser) > 0 {
		return false
	}
	in.accepting = false
	return true
}
