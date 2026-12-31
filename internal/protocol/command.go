package protocol

import (
	"commandcenter/internal/command"
	"errors"
	"maps"
	"strings"
	"time"
)

type CommandRequest struct {
	ID        string
	Domain    string
	Operation string
	Options   map[string]string
}
type CommandResponse struct {
	CommandID string
	Accepted  bool
	Error     string
}
type CommandResult struct {
	CommandID  string
	Output     string
	Error      string
	Unknown    bool
	StartedAt  time.Time
	FinishedAt time.Time
}
type CommandProgress struct {
	CommandID string
	Message   string
	Progress  int
}

func NewCommandRequest(cmd command.Command) CommandRequest {
	return CommandRequest{
		ID:        cmd.ID,
		Domain:    cmd.Domain,
		Operation: cmd.Operation,
		Options:   maps.Clone(cmd.Options),
	}
}
func NewInternalCommandResult(deviceID string, result CommandResult) command.CommandResult {
	return command.CommandResult{
		CommandID:  result.CommandID,
		DeviceID:   deviceID,
		Output:     result.Output,
		Error:      result.Error,
		Unknown:    result.Unknown,
		StartedAt:  result.StartedAt,
		FinishedAt: result.FinishedAt,
	}
}

func (p CommandProgress) Validate() error {
	if strings.TrimSpace(p.CommandID) == "" {
		return errors.New("command id empty")
	}
	if strings.TrimSpace(p.Message) == "" {
		return errors.New("progress message empty")
	}
	if p.Progress < 0 || p.Progress > 100 {
		return errors.New("invalid progress percentage")
	}
	return nil
}

func (r CommandResponse) Validate() error {
	if strings.TrimSpace(r.CommandID) == "" {
		return errors.New("command id empty")
	}
	if r.Accepted && strings.TrimSpace(r.Error) != "" {
		return errors.New("error field not empty")
	}
	if !r.Accepted && strings.TrimSpace(r.Error) == "" {
		return errors.New("error field should not be empty")
	}
	return nil
}
