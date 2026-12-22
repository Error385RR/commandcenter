package command

import (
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
)

var allowedTransitions = map[CommandStatus][]CommandStatus{
	QUEUED:     {DISPATCHED, CANCELLED, EXPIRED, REJECTED},
	DISPATCHED: {ACCEPTED, REJECTED, FAILED},
	ACCEPTED:   {RUNNING, FAILED},
	RUNNING:    {SUCCEEDED, FAILED, RECOVERING},
	RECOVERING: {RUNNING, SUCCEEDED, FAILED},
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
