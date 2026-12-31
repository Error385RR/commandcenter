package command

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	QUEUED     CommandStatus = "QUEUED"
	DISPATCHED CommandStatus = "DISPATCHED"
	ACCEPTED   CommandStatus = "ACCEPTED"
	RUNNING    CommandStatus = "RUNNING"
	RECOVERING CommandStatus = "RECOVERING"
	SUCCEEDED  CommandStatus = "SUCCEEDED"
	FAILED     CommandStatus = "FAILED"
	EXPIRED    CommandStatus = "EXPIRED"
	CANCELLED  CommandStatus = "CANCELLED"
	REJECTED   CommandStatus = "REJECTED"

	// RECOVERY_REQUIRED: the coordinator cannot tell what happened and must ask the agent.
	RECOVERY_REQUIRED CommandStatus = "RECOVERY_REQUIRED"
	// UNKNOWN: the outcome cannot be determined. It is terminal.
	UNKNOWN CommandStatus = "UNKNOWN"
)

var allowedTransitions = map[CommandStatus][]CommandStatus{
	QUEUED:            {DISPATCHED, CANCELLED, EXPIRED, REJECTED},
	DISPATCHED:        {ACCEPTED, REJECTED, FAILED, RECOVERY_REQUIRED},
	ACCEPTED:          {RUNNING, SUCCEEDED, FAILED, RECOVERY_REQUIRED, UNKNOWN},
	RUNNING:           {SUCCEEDED, FAILED, RECOVERING, RECOVERY_REQUIRED, UNKNOWN},
	RECOVERING:        {RUNNING, SUCCEEDED, FAILED, RECOVERY_REQUIRED, UNKNOWN},
	RECOVERY_REQUIRED: {RECOVERING, SUCCEEDED, FAILED, UNKNOWN},
}

func GetTransitions() map[CommandStatus][]CommandStatus {
	result := make(map[CommandStatus][]CommandStatus)

	for status, transitions := range allowedTransitions {
		result[status] = append([]CommandStatus{}, transitions...)
	}

	return result
}

func CanTransition(from, to CommandStatus) bool {
	if validTransitions, ok := allowedTransitions[from]; ok {
		if exists := slices.Contains(validTransitions, to); exists {
			return true
		}
	}
	return false
}
func (c *Command) Touch() {
	c.UpdatedAt = time.Now()
}

func (c *Command) Validate() error {
	if _, err := CommandVerifier(*c); err != nil {
		return err
	}
	if c.External {
		if c.TargetDevice == "" {
			return errors.New("command requires a target device")
		}
		return nil
	}
	if _, err := ValidateCommand(*c); err != nil {
		return err
	}
	return nil
}

func (c *Command) TransitionTo(next CommandStatus) error {
	if !CanTransition(c.Status, next) {
		return fmt.Errorf("cannot transition from %s to %s", c.Status, next)
	}

	c.Status = next
	c.Touch()
	return nil
}
