package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/interaction/questions"
	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/sessionlog"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// A run has no fixed length. Instead it checks in with the user when it is
// stuck or has done a lot of work. A failed step is one in which every tool
// call failed; one missing file among five reads is not a failure.
const (
	failedStepsReminder  = 5 // tell the model to try something else
	failedStepsLimit     = 8 // ask the user
	stepsBetweenCheckIns = 50
	costBetweenCheckIns  = 5.0 // US dollars, for providers that report the cost
)

const (
	answerKeepGoing = "Keep going"
	answerKeepTry   = "Keep trying"
	answerStop      = "Stop here"
)

// workDone is what the current turn has done so far.
type workDone struct {
	started     time.Time
	steps       int
	cost        float64
	failedSteps int // in a row
	lastFailure string
	askedSteps  int // steps and cost at the last check-in
	askedCost   float64
	added       string // what the user added to the request during the turn
}

// SetQuestions lets a run ask the user whether to go on.
func (a *Agent) SetQuestions(service *questions.Service) { a.questions = service }

// noteTools counts a step whose tool calls all failed.
func (w *workDone) noteTools(observations []Observation) {
	if len(observations) == 0 || slices.ContainsFunc(observations, func(o Observation) bool { return o.Success }) {
		w.failedSteps = 0
		return
	}
	w.failedSteps++
	w.lastFailure = observations[len(observations)-1].Output
}

// checkIn asks the user whether to go on, when there is a reason to and
// somebody to ask. An error ends the run.
func (a *Agent) checkIn(ctx context.Context, session *Session) error {
	work := &a.work
	stuck := work.failedSteps >= failedStepsLimit
	long := work.steps-work.askedSteps >= stepsBetweenCheckIns || work.cost-work.askedCost >= costBetweenCheckIns
	if !stuck && (!long || tools.NormalizeApprovalMode(session.ApprovalMode) == tools.ApprovalSuperman) {
		return nil
	}
	// A subagent's question would not reach the user.
	if a.questions.Provider() == nil || session.Origin == "subagent" {
		if stuck {
			return fmt.Errorf("stopped after %d steps in a row that all failed. The last one: %s", work.failedSteps, firstWords(work.lastFailure))
		}
		return nil
	}
	question := questions.Question{
		ID: "continue", Header: "Still working", Question: "Supremo has been working for " + workText(*work) + ". Keep going?",
		Options: []questions.QuestionOption{
			{Label: answerKeepGoing, Description: "Supremo asks again after as much work"},
			{Label: answerStop, Description: "Changes made so far stay"},
		},
	}
	if stuck {
		question.Header = "Stuck"
		question.Question = fmt.Sprintf("The last %d steps all failed. What should Supremo do?", work.failedSteps)
		question.Detail = "Last problem: " + firstWords(work.lastFailure)
		question.Options[0] = questions.QuestionOption{Label: answerKeepTry, Description: "Supremo looks for another way by itself"}
	}
	answers, err := a.questions.Ask(ctx, questions.Request{SessionID: session.ID, RunID: sessionlog.EventMetaFromContext(ctx).CorrelationID, Questions: []questions.Question{question}})
	if err != nil {
		return err
	}
	work.failedSteps, work.askedSteps, work.askedCost = 0, work.steps, work.cost
	for _, answer := range answers.Answers {
		for _, text := range append(answer.Selected, answer.Custom) {
			switch text = strings.TrimSpace(text); text {
			case "", answerKeepGoing, answerKeepTry:
			case answerStop:
				return context.Canceled // the same as pressing esc
			default: // the user's own words
				a.inbox.Offer(models.Message{Role: models.RoleUser, Content: text})
			}
		}
	}
	return nil
}

func workText(work workDone) string {
	elapsed := time.Since(work.started)
	text := fmt.Sprintf("%d seconds", int(elapsed.Seconds()))
	if minutes := int(elapsed.Minutes()); minutes == 1 {
		text = "1 minute"
	} else if minutes > 1 {
		text = fmt.Sprintf("%d minutes", minutes)
	}
	text += fmt.Sprintf(" and taken %d steps", work.steps)
	if work.cost > 0 {
		text += fmt.Sprintf(", for $%.2f", work.cost)
	}
	return text
}

func firstWords(text string) string {
	lines := strings.FieldsFunc(strings.TrimPrefix(text, "Error: "), func(r rune) bool { return r == '\n' || r == '\r' })
	text = strings.Join(strings.Fields(strings.Join(lines, " · ")), " ")
	if runes := []rune(text); len(runes) > 200 {
		return string(runes[:200]) + "…"
	}
	return text
}
