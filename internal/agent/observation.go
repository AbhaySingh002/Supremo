package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// Observation represents the result of a tool execution formatted for LLM context.
type Observation struct {
	ToolName   string            `json:"tool_name"`
	Success    bool              `json:"success"`
	Status     tools.ToolStatus  `json:"status"`
	ArtifactID string            `json:"artifact_id,omitempty"`
	Output     string            `json:"output"`
	Result     *tools.ToolResult `json:"-"`
}

// maxToolTextChars bounds one tool result as the model sees it (about 10k
// tokens). Longer output keeps its head and tail with an omission marker.
const maxToolTextChars = 40_000

// NewObservation converts a ToolResult or an execution error into a standard Observation.
func NewObservation(toolName string, result *tools.ToolResult, err error) Observation {
	if err != nil {
		return buildObservation(toolName, tools.ToolStatusFailed, false, "", "", err)
	}
	if result == nil {
		return buildObservation(toolName, tools.ToolStatusFailed, false, "no execution result returned from tool", "", nil)
	}
	return Observation{ToolName: toolName, Success: result.Success, Status: result.Status, ArtifactID: result.ArtifactID, Output: renderToolText(result), Result: result}
}

func buildObservation(toolName string, status tools.ToolStatus, success bool, message string, artifactID string, err error) Observation {
	text := message
	if err != nil {
		text = "Error: " + err.Error()
	} else if !success {
		text = "Error: " + message
	}
	return Observation{ToolName: toolName, Success: success, Status: status, ArtifactID: artifactID, Output: boundToolText(text)}
}

// renderToolText is the model-facing form of a tool result: plain text, not
// escaped JSON. The status line and small fields come first and large bodies
// (file content, command output) last, so a cut never drops the metadata the
// model needs to continue, such as the returned line range.
func renderToolText(result *tools.ToolResult) string {
	var parts []string
	message := strings.TrimSpace(result.Message)
	if !result.Success {
		reason := message
		if result.Error != nil && result.Error.Message != "" {
			reason = result.Error.Message
		}
		parts = append(parts, "Error: "+reason)
	} else if message != "" {
		parts = append(parts, message)
	}
	data := result.Data
	if data == nil && result.Preview != "" && result.Preview != result.Message {
		var parsed map[string]any
		if json.Unmarshal([]byte(result.Preview), &parsed) == nil {
			data = parsed
		} else {
			parts = append(parts, result.Preview)
		}
	}
	if body := renderToolData(data); body != "" {
		parts = append(parts, body)
	}
	return boundToolText(strings.Join(parts, "\n\n"))
}

func renderToolData(data map[string]any) string {
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var fields, bodies []string
	for _, key := range keys {
		value := data[key]
		if hiddenToolField(key, value, data) {
			continue
		}
		switch v := value.(type) {
		case string:
			if strings.Contains(v, "\n") || len(v) > 200 {
				bodies = append(bodies, key)
				continue
			}
			fields = append(fields, key+": "+v)
		case []any:
			if line := renderList(v); line != "" {
				fields = append(fields, key+":"+line)
			}
		case map[string]any:
			encoded, _ := json.Marshal(v)
			fields = append(fields, key+": "+string(encoded))
		default:
			fields = append(fields, fmt.Sprintf("%s: %v", key, v))
		}
	}
	out := strings.Join(fields, "\n")
	for _, key := range bodies {
		text := strings.TrimRight(data[key].(string), "\n")
		if len(bodies) == 1 && (key == "content" || key == "output") {
			out += "\n\n" + text
		} else {
			out += "\n\n" + key + ":\n" + text
		}
	}
	return strings.TrimSpace(out)
}

// hiddenToolField drops fields that carry no information for the model:
// internal identifiers, empty values, full-length hashes (tools put a short
// hash in their message), and tails duplicated by the full field.
func hiddenToolField(key string, value any, data map[string]any) bool {
	switch key {
	case "artifact_id", "metadata", "affected_entities":
		return true
	}
	switch v := value.(type) {
	case nil:
		return true
	case string:
		if v == "" || (len(v) == 64 && isHex(v)) {
			return true
		}
		if base, ok := strings.CutSuffix(key, "_tail"); ok {
			if full, _ := data[base].(string); full != "" {
				return true
			}
		}
	case bool:
		return !v
	case []any:
		return len(v) == 0
	}
	return false
}

func renderList(items []any) string {
	var b strings.Builder
	for _, item := range items {
		b.WriteString("\n- ")
		switch v := item.(type) {
		case string:
			b.WriteString(v)
		default:
			encoded, _ := json.Marshal(v)
			b.Write(encoded)
		}
	}
	return b.String()
}

func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// boundToolText keeps the head and tail of oversized output, cutting on rune
// boundaries, and tells the model how to see the omitted part.
func boundToolText(text string) string {
	if len(text) <= maxToolTextChars {
		return text
	}
	head := maxToolTextChars * 3 / 4
	tail := maxToolTextChars - head
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	tailStart := len(text) - tail
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	omitted := tailStart - head
	return text[:head] + fmt.Sprintf("\n\n[… %d characters omitted. Narrow the request (a line range, a pattern, or a path) to see them …]\n\n", omitted) + text[tailStart:]
}

func mutatingInvalidation(scope string, obs Observation) []string {
	if scope != "" {
		return []string{scope}
	}
	if obs.Result == nil {
		return nil
	}
	var scopes []string
	for _, entity := range obs.Result.AffectedEntities {
		if entity.Path != "" {
			scopes = append(scopes, entity.Path)
		}
	}
	return scopes
}

func logResolvedToolExecution(call models.ToolCall, canonical string, mode string, obs Observation, err error, duration time.Duration, invalidation []string) {
	diagnostics := ""
	var mutations []string
	artifactID := obs.ArtifactID
	if obs.Result != nil {
		if artifactID == "" {
			artifactID = obs.Result.ArtifactID
		}
		for _, d := range obs.Result.Diagnostics {
			if diagnostics != "" {
				diagnostics += "; "
			}
			diagnostics += d.Code + ": " + d.Message
		}
		if obs.Result.Error != nil && obs.Result.Error.Message != "" {
			if diagnostics != "" {
				diagnostics += "; "
			}
			diagnostics += obs.Result.Error.Message
		} else if obs.Result.Message != "" && !obs.Success {
			if diagnostics != "" {
				diagnostics += "; "
			}
			diagnostics += obs.Result.Message
		}
		for _, entity := range obs.Result.AffectedEntities {
			label := entity.Kind
			if entity.Path != "" {
				if label != "" {
					label += ":"
				}
				label += entity.Path
			}
			if label != "" {
				mutations = append(mutations, label)
			}
		}
	}
	if err != nil {
		if diagnostics != "" {
			diagnostics += "; "
		}
		diagnostics += err.Error()
	}
	LogToolExecution(ToolExecutionLogParams{
		ToolName:              call.Name,
		ToolCallID:            call.ID,
		RawArguments:          string(call.Arguments),
		CanonicalArguments:    canonical,
		ExecutionMode:         mode,
		ArtifactID:            artifactID,
		Success:               obs.Success && err == nil,
		Diagnostics:           diagnostics,
		Duration:              duration,
		Mutations:             mutations,
		FreshnessInvalidation: invalidation,
	})
}
