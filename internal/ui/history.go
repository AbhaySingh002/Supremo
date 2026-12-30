package ui

import (
	"encoding/json"

	"github.com/AbhaySingh002/supremo/internal/api"
)

type durableToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func durableToolCalls(messages []api.Message) map[string]durableToolCall {
	calls := make(map[string]durableToolCall)
	for _, message := range messages {
		for _, part := range message.Parts {
			var call durableToolCall
			if part.Kind == "assistant_tool_call" && json.Unmarshal(part.Metadata, &call) == nil && call.ID != "" {
				calls[call.ID] = call
			}
		}
	}
	return calls
}

// transcriptFromMessages rebuilds the conversation of a saved chat with the
// same entries live events produce.
func (m Model) transcriptFromMessages(messages []api.Message) []transcriptEntry {
	calls := durableToolCalls(messages)
	entries := make([]transcriptEntry, 0, len(messages))
	for _, message := range messages {
		content := messageText(message)
		kind := entryStatus
		switch message.Role {
		case "tool":
			tool, callID, artifactID := toolMessageIdentity(message)
			entry := transcriptEntry{kind: entryTool, tool: tool, toolCallID: callID, artifactID: artifactID}
			if call, ok := calls[callID]; ok {
				entry.arguments = string(call.Arguments)
				if call.Name != "" {
					entry.tool = call.Name
				}
			}
			if entry.tool == "todo_write" {
				continue
			}
			status := "completed"
			if toolResultFailed(content) {
				status = "failed"
			}
			finishTool(&entry, status, content)
			entries = append(entries, entry)
			continue
		case "user":
			kind = entryUser
		case "assistant":
			kind = entryAssistant
		case "system":
		default:
			continue
		}
		if content = cleanText(content); content != "" {
			entries = append(entries, transcriptEntry{kind: kind, content: content})
		}
	}
	return entries
}

func toolMessageIdentity(message api.Message) (tool, callID, artifactID string) {
	tool = "tool"
	for _, part := range message.Parts {
		if part.Kind != "tool_result" {
			continue
		}
		artifactID = part.ArtifactID
		var metadata struct {
			ToolName   string `json:"tool_name"`
			ToolCallID string `json:"tool_call_id"`
		}
		if json.Unmarshal(part.Metadata, &metadata) == nil {
			if metadata.ToolName != "" {
				tool = metadata.ToolName
			}
			callID = metadata.ToolCallID
		}
	}
	return tool, callID, artifactID
}
