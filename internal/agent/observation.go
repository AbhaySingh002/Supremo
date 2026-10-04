package agent

import (
	"encoding/json"
	"fmt"
	"time"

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

type compactToolPayload struct {
	Tool       string           `json:"tool"`
	Success    bool             `json:"success"`
	Status     tools.ToolStatus `json:"status,omitempty"`
	ArtifactID string           `json:"artifact_id,omitempty"`
	Message    string           `json:"message,omitempty"`
	Data       any              `json:"data,omitempty"`
	Preview    string           `json:"preview,omitempty"`
	Error      string           `json:"error,omitempty"`
}

// NewObservation converts a ToolResult or an execution error into a standard Observation.
func NewObservation(toolName string, result *tools.ToolResult, err error) Observation {
	if err != nil {
		return buildObservation(toolName, tools.ToolStatusFailed, false, "", "", err)
	}
	if result == nil {
		return buildObservation(toolName, tools.ToolStatusFailed, false, "no execution result returned from tool", "", nil)
	}
	payload := compactToolPayload{
		Tool:       toolName,
		Success:    result.Success,
		Status:     result.Status,
		ArtifactID: result.ArtifactID,
		Message:    result.Message,
	}
	if result.Error != nil && result.Error.Message != "" {
		payload.Error = result.Error.Message
	}
	if result.Data != nil {
		payload.Data = result.Data
	} else if result.Preview != "" {
		var parsed any
		if json.Unmarshal([]byte(result.Preview), &parsed) == nil {
			payload.Data = parsed
		} else {
			payload.Preview = result.Preview
		}
	}
	out, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return buildObservation(toolName, result.Status, result.Success, result.Message, result.ArtifactID, nil)
	}
	return Observation{ToolName: toolName, Success: result.Success, Status: result.Status, ArtifactID: result.ArtifactID, Output: string(out), Result: result}
}

func buildObservation(toolName string, status tools.ToolStatus, success bool, message string, artifactID string, err error) Observation {
	payload := compactToolPayload{
		Tool:       toolName,
		Success:    success,
		Status:     status,
		ArtifactID: artifactID,
		Message:    message,
	}
	if err != nil {
		payload.Error = err.Error()
	}

	out, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		// Fallback to plain text if JSON marshal fails
		return Observation{
			ToolName:   toolName,
			Success:    success,
			Status:     status,
			ArtifactID: artifactID,
			Output:     fmt.Sprintf("Tool: %s\nSuccess: %v\nMessage: %s", toolName, success, message),
		}
	}

	return Observation{
		ToolName:   toolName,
		Success:    success,
		Status:     status,
		ArtifactID: artifactID,
		Output:     string(out),
	}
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
