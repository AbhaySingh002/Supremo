package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/sessionlog"
	"github.com/AbhaySingh002/supremo/internal/state"
)

const (
	PruneThresholdChars = 8192
	PruneHeadChars      = 4096
	PruneTailChars      = 1024
	PruneMarker         = "\n\n[... tool result middle pruned ...]\n\n"
)

// PruneText deterministically slices oversized text into head + marker + tail using Unicode runes.
func PruneText(content string) (string, bool) {
	runes := []rune(content)
	if len(runes) <= PruneThresholdChars {
		return content, false
	}
	if strings.Contains(content, PruneMarker) {
		return content, false // idempotent
	}
	pruned := string(runes[:PruneHeadChars]) + PruneMarker + string(runes[len(runes)-PruneTailChars:])
	return pruned, true
}

// ToolResultPruner implements deterministic ToolResult pruning.
type ToolResultPruner struct{}

// NewToolResultPruner constructs a new ToolResultPruner.
func NewToolResultPruner() *ToolResultPruner {
	return &ToolResultPruner{}
}

// Older tool results are cleared before any result is cut: the model rarely
// needs a stale file read or command log verbatim, and clearing old results
// avoids both compaction and cutting the evidence it is working with now.
const (
	keepRecentToolResults = 5
	clearMinChars         = 2_000
	ClearedMarker         = "[… the rest of this earlier result was cleared to save context; re-run the tool if you need it again]"
)

type toolResultNode struct {
	event SessionEvent
	msg   *models.Message
}

// Prune reduces tool results on the active Surface and commits replacement
// events. It first clears large results older than the newest few; only if
// none qualify does it cut oversized results, recent ones included, to head
// and tail.
func (p *ToolResultPruner) Prune(ctx context.Context, store state.EventStore, session *Session) (int, error) {
	if session == nil {
		return 0, nil
	}
	session.ensureSurface()

	var results []toolResultNode
	for _, seq := range session.Nodes() {
		event, ok := session.eventBySeq(seq)
		if !ok || event.Type != EventToolResult {
			continue
		}
		msg, ok := deriveEventMessage(event)
		if !ok || msg == nil || msg.Content == "" {
			continue
		}
		results = append(results, toolResultNode{event: event, msg: msg})
	}

	cleared := 0
	for _, node := range results[:max(0, len(results)-keepRecentToolResults)] {
		content := node.msg.Content
		if len([]rune(content)) <= clearMinChars || strings.Contains(content, ClearedMarker) {
			continue
		}
		if err := replaceToolResult(ctx, store, session, node, clearedToolResult(content)); err != nil {
			return cleared, err
		}
		cleared++
	}
	if cleared > 0 {
		return cleared, nil
	}

	pruned := 0
	for _, node := range results {
		content, changed := PruneText(node.msg.Content)
		if !changed {
			continue
		}
		if err := replaceToolResult(ctx, store, session, node, content); err != nil {
			return pruned, err
		}
		pruned++
	}
	return pruned, nil
}

// clearedToolResult keeps a result's first line (its status or header, such
// as a file path and line range) and drops the rest.
func clearedToolResult(content string) string {
	first, _, _ := strings.Cut(content, "\n")
	if runes := []rune(first); len(runes) > 200 {
		first = string(runes[:200]) + "…"
	}
	return first + "\n" + ClearedMarker
}

// replaceToolResult records the reduction metric and a surface replacement
// that keeps the original ToolCallID, ToolName, and causality.
func replaceToolResult(ctx context.Context, store state.EventStore, session *Session, node toolResultNode, content string) error {
	original := node.msg.Content
	metric, err := sessionlog.New(EventCompactionPrune, sessionlog.CompactionPayload{
		TargetSeq: node.event.Seq, ToolCallID: node.msg.ToolCallID, ToolName: node.msg.ToolName,
		OriginalChars: len([]rune(original)), PrunedChars: len([]rune(content)), CharactersSaved: len([]rune(original)) - len([]rune(content)),
	})
	if err != nil {
		return err
	}
	if err := appendAndApplySessionEvent(ctx, store, session, metric); err != nil {
		return fmt.Errorf("apply compaction/prune metric: %w", err)
	}
	replacementMsg := *node.msg
	replacementMsg.Content = content
	replacement, err := sessionlog.New(EventToolResult, replacementMsg)
	if err != nil {
		return err
	}
	replacement.Message = replacementMsg
	replacement.SurfaceOp = &SurfaceOp{Kind: surfaceOpReplace, StartSeq: node.event.Seq, EndSeq: node.event.Seq}
	replacement.SourceEventSeqs = []int64{node.event.Seq}
	if err := appendAndApplySessionEvent(ctx, store, session, replacement); err != nil {
		return fmt.Errorf("apply pruned tool/result replacement: %w", err)
	}
	return nil
}
