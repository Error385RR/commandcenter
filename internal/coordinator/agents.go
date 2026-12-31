package coordinator

import (
	"errors"
	"maps"
	"slices"
	"time"

	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/device"
)

// Connect records that an agent is alive and replaces its manifest.
// Heartbeats that change nothing are not written to the store.
func (c *Coordinator) Connect(id, name, os string, manifests []capability.Manifest) error {
	d, err := device.NewDevice(id, name, os)
	if err != nil {
		return err
	}
	if err := capability.ValidateManifests(manifests); err != nil {
		return err
	}
	declared := make(map[string]capability.Manifest, len(manifests))
	names := make([]string, 0, len(manifests))
	for _, m := range manifests {
		m.Options = slices.Clone(m.Options)
		declared[m.Name] = m
		names = append(names, m.Name)
	}
	slices.Sort(names)
	c.mu.Lock()
	defer c.mu.Unlock()
	d.Status, d.LastHeartbeat = device.ONLINE, time.Now()
	old, known := c.devices[id]
	same := known && old.Name == name && old.OS == os && maps.EqualFunc(c.manifests[id], declared,
		func(a, b capability.Manifest) bool { return a.Hash() == b.Hash() })
	if same {
		c.devices[id] = d
		return nil
	}
	previous := c.manifests[id]
	c.manifests[id] = declared
	if err := c.putDevice(d, names); err != nil {
		c.manifests[id] = previous
		return err
	}
	return nil
}

// ExpireDue expires queued commands whose time has passed.
func (c *Coordinator) ExpireDue() error {
	var errs []error
	for _, cmd := range c.ListActiveCommands() {
		if cmd.Status == command.QUEUED {
			errs = append(errs, c.ExpireCommand(cmd.ID))
		}
	}
	return errors.Join(errs...)
}

// MarkStale sets devices offline when their heartbeat is older than timeout.
func (c *Coordinator) MarkStale(timeout time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, d := range c.devices {
		if d.Status == device.ONLINE && time.Since(d.LastHeartbeat) > timeout {
			d.Status = device.OFFLINE
			c.devices[id] = d
			c.interrupt(id)
		}
	}
}

// NextCommand returns the oldest command the device still owes an answer for.
// Unfinished commands are delivered again, so agents must ignore repeats.
func (c *Coordinator) NextCommand(deviceID string) (command.Command, bool, error) {
	if _, err := c.GetDevice(deviceID); err != nil {
		return command.Command{}, false, errors.New("unknown device")
	}
	var sent, queued command.Command
	for _, cmd := range c.ListActiveCommands() {
		if cmd.TargetDevice != deviceID {
			continue
		}
		target := &sent
		if cmd.Status == command.QUEUED {
			target = &queued
		}
		if target.ID == "" || cmd.CreatedAt.Before(target.CreatedAt) {
			*target = cmd
		}
	}
	// A command nobody accepted has not run, so it is safe to fail it when stale.
	if sent.Status == command.DISPATCHED && !sent.ExpiresAt.IsZero() && !time.Now().Before(sent.ExpiresAt) {
		return command.Command{}, false, c.TransitionCommand(sent.ID, command.FAILED)
	}
	// A grant removed after dispatch still blocks anything not yet accepted.
	if sent.Status == command.DISPATCHED && !c.permitted(deviceID, sent.Domain+"."+sent.Operation) {
		return command.Command{}, false, c.TransitionCommand(sent.ID, command.FAILED)
	}
	if sent.ID != "" {
		return sent, true, nil
	}
	if queued.ID == "" {
		return command.Command{}, false, nil
	}
	if err := c.PrepareCommandDispatch(queued.ID); err != nil {
		return command.Command{}, false, err
	}
	cmd, err := c.GetCommand(queued.ID)
	return cmd, err == nil, err
}

// interrupt marks a device's accepted work as needing reconciliation. An empty
// id means every device. It requires c.mu to be held. A failed save leaves the
// command as it was.
func (c *Coordinator) interrupt(id string) {
	for _, cmd := range c.commands {
		if id != "" && cmd.TargetDevice != id {
			continue
		}
		switch cmd.Status {
		case command.ACCEPTED, command.RUNNING, command.RECOVERING:
			cmd.Status, cmd.UpdatedAt = command.RECOVERY_REQUIRED, time.Now()
			_ = c.putCommand(cmd)
		}
	}
}

// abandon closes everything a revoked device still owed. It requires c.mu.
func (c *Coordinator) abandon(id string) error {
	for _, cmd := range c.commands {
		if cmd.TargetDevice != id {
			continue
		}
		var next command.CommandStatus
		switch cmd.Status {
		case command.QUEUED:
			next = command.CANCELLED
		case command.DISPATCHED:
			next = command.FAILED
		case command.ACCEPTED, command.RUNNING, command.RECOVERING, command.RECOVERY_REQUIRED:
			next = command.UNKNOWN
		default:
			continue
		}
		cmd.Status, cmd.UpdatedAt = next, time.Now()
		cmd.RejectionReason = "device was revoked"
		if err := c.putCommand(cmd); err != nil {
			return err
		}
	}
	return nil
}
