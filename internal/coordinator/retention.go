package coordinator

import (
	"errors"
	"time"

	"commandcenter/internal/command"
)

// reconcileLimit is how long interrupted work waits for its device. It must stay
// well below the agent's journal retention, or a command could run twice.
const reconcileLimit = 30 * 24 * time.Hour

// GiveUpStale marks long-interrupted commands as UNKNOWN.
func (c *Coordinator) GiveUpStale() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var errs []error
	for _, cmd := range c.commands {
		if cmd.Status == command.RECOVERY_REQUIRED && time.Since(cmd.CreatedAt) > reconcileLimit {
			cmd.Status, cmd.UpdatedAt = command.UNKNOWN, time.Now()
			errs = append(errs, c.putCommand(cmd))
		}
	}
	return errors.Join(errs...)
}

// Prune deletes finished commands and their results last updated before cutoff.
func (c *Coordinator) Prune(cutoff time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ids []string
	var records []Record
	for id, cmd := range c.commands {
		if len(command.GetTransitions()[cmd.Status]) == 0 && cmd.UpdatedAt.Before(cutoff) {
			ids = append(ids, id)
			records = append(records, Record{Kind: "command", ID: id}, Record{Kind: "result", ID: id})
		}
	}
	if c.store != nil && len(records) > 0 {
		if err := c.store.Delete(records...); err != nil {
			return 0, err
		}
	}
	for _, id := range ids {
		delete(c.commands, id)
		delete(c.results, id)
	}
	return len(ids), nil
}
