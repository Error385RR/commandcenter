package command

import (
	"errors"
	"strings"
	"time"
)

type CommandResult struct {
	CommandID  string
	DeviceID   string
	Output     string
	Error      string
	Unknown    bool // the command may or may not have run
	StartedAt  time.Time
	FinishedAt time.Time
}

func (cr *CommandResult) Validate() error {
	if strings.TrimSpace(cr.CommandID) == "" {
		return errors.New("empty command id")
	}
	if strings.TrimSpace(cr.DeviceID) == "" {
		return errors.New("empty device id")
	}
	if cr.StartedAt.IsZero() {
		return errors.New("empty start time")
	}
	if cr.FinishedAt.IsZero() {
		return errors.New("empty finished time")
	}
	if cr.FinishedAt.Before(cr.StartedAt) {
		return errors.New("finished time cannot be before start time")
	}
	return nil
}
