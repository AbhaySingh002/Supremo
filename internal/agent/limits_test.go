package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/interaction/questions"
	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/providers"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// answering plays the user: one reply per question.
type answering struct {
	replies []questions.Answer
	asked   []questions.Question
}

func (a *answering) Ask(_ context.Context, request questions.Request) (questions.AnswerSet, error) {
	a.asked = append(a.asked, request.Questions[0])
	reply := a.replies[0]
	a.replies = a.replies[1:]
	return questions.AnswerSet{Answers: []questions.Answer{reply}}, nil
}

func probeCall(n int) *providers.Completion {
	return &providers.Completion{ToolCalls: []models.ToolCall{{ID: "c", Name: "probe", Arguments: json.RawMessage(`{}`)}}}
}

func TestALongRunAsksWhetherToGoOn(t *testing.T) {
	user := &answering{replies: []questions.Answer{{Selected: []string{answerKeepGoing}}, {Selected: []string{answerStop}}}}
	provider := &scriptedProvider{chat: func(_ context.Context, n int, _ *models.Prompt) (*providers.Completion, error) {
		return probeCall(n), nil
	}}
	worker, session := driverAgent(t, provider, &probeTool{}, &driverLifecycle{})
	worker.SetQuestions(questions.NewService(user))
	_, err := worker.Run(context.Background(), session, "x")
	if !errors.Is(err, context.Canceled) || provider.calls != 2*stepsBetweenCheckIns || len(user.asked) != 2 {
		t.Fatalf("%d steps, %d questions, %v", provider.calls, len(user.asked), err)
	}
	if text := user.asked[0].Question; !strings.Contains(text, "taken 50 steps. Keep going?") {
		t.Fatalf("question = %q", text)
	}

	cost := 3.0
	user.replies, user.asked = []questions.Answer{{Selected: []string{answerStop}}}, nil
	provider.calls, provider.chat = 0, func(_ context.Context, n int, _ *models.Prompt) (*providers.Completion, error) {
		completion := probeCall(n)
		completion.Usage.CostUSD = &cost
		return completion, nil
	}
	if _, err := worker.Run(context.Background(), session, "x"); !errors.Is(err, context.Canceled) || provider.calls != 2 || !strings.Contains(user.asked[0].Question, "for $6.00") {
		t.Fatalf("after %d paid steps: %v, %+v", provider.calls, err, user.asked)
	}
}

func TestAStuckRunAsksAndListens(t *testing.T) {
	user := &answering{replies: []questions.Answer{{Custom: "the file is called b.txt"}}}
	reminded := false
	life := &driverLifecycle{}
	provider := &scriptedProvider{}
	provider.chat = func(_ context.Context, n int, prompt *models.Prompt) (*providers.Completion, error) {
		reminded = reminded || strings.Contains(prompt.Reminder, "last 5 steps all failed")
		if n == failedStepsLimit {
			return &providers.Completion{Text: "found it"}, nil
		}
		return probeCall(n), nil
	}
	worker, session := driverAgent(t, provider, &probeTool{err: errors.New("no such file")}, life)
	worker.SetQuestions(questions.NewService(user))
	text, err := worker.Run(context.Background(), session, "x")
	if err != nil || text != "found it" || !reminded {
		t.Fatalf("%q, %v, reminded %t", text, err, reminded)
	}
	if len(user.asked) != 1 || !strings.Contains(user.asked[0].Detail, "no such file") {
		t.Fatalf("asked %+v", user.asked)
	}
	if last := life.histories[len(life.histories)-1]; last[len(last)-1].Content != "the file is called b.txt" {
		t.Fatalf("the model did not read the user's answer: %#v", last[len(last)-1])
	}
}

func TestOneFailureAmongManyIsNoFailedStep(t *testing.T) {
	work := workDone{failedSteps: 4}
	work.noteTools([]Observation{{Success: false}, {Success: true}, {Success: false}})
	if work.failedSteps != 0 {
		t.Fatal("a step that got something done counts as failed")
	}
	work.noteTools([]Observation{{Output: "a"}, {Output: "b"}})
	if work.failedSteps != 1 || work.lastFailure != "b" {
		t.Fatalf("%+v", work)
	}
}

func TestSupermanIsNotAsked(t *testing.T) {
	user := &answering{}
	provider := &scriptedProvider{chat: func(_ context.Context, n int, _ *models.Prompt) (*providers.Completion, error) {
		if n > stepsBetweenCheckIns {
			return &providers.Completion{Text: "done"}, nil
		}
		return probeCall(n), nil
	}}
	worker, session := driverAgent(t, provider, &probeTool{}, &driverLifecycle{})
	worker.SetQuestions(questions.NewService(user))
	session.ApprovalMode = tools.ApprovalSuperman
	if text, err := worker.Run(context.Background(), session, "x"); err != nil || text != "done" || len(user.asked) != 0 {
		t.Fatalf("%q, %v, asked %d times", text, err, len(user.asked))
	}
}
