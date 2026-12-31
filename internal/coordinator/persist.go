package coordinator

import (
	"encoding/json"
	"fmt"

	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/device"
)

// Record is one stored item. Save must write all records or none.
type Record struct {
	Kind, ID string
	Data     []byte
}

type Store interface {
	Save(...Record) error
	Delete(...Record) error // uses Kind and ID only
	Load() ([]Record, error)
}

type deviceRecord struct {
	Device       device.Device
	Capabilities []string
	Manifests    map[string]capability.Manifest `json:",omitempty"`
}

// Open returns a coordinator that restores from store and writes through to it.
// Restored devices are offline until their agent reconnects.
func Open(store Store) (*Coordinator, error) {
	c := NewCoordinator()
	records, err := store.Load()
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		switch r.Kind {
		case "command":
			var v command.Command
			err = json.Unmarshal(r.Data, &v)
			c.commands[r.ID] = v
		case "result":
			var v command.CommandResult
			err = json.Unmarshal(r.Data, &v)
			c.results[r.ID] = v
		case "peer":
			var v Peer
			err = json.Unmarshal(r.Data, &v)
			c.peers[r.ID] = v
		case "device":
			var v deviceRecord
			err = json.Unmarshal(r.Data, &v)
			v.Device.Status = device.OFFLINE
			c.devices[r.ID] = v.Device
			c.deviceCapabilities[r.ID] = v.Capabilities
			c.manifests[r.ID] = v.Manifests
		}
		if err != nil {
			return nil, fmt.Errorf("restore %s %s: %w", r.Kind, r.ID, err)
		}
	}
	c.store = store
	// Work that was in flight when the coordinator stopped must be reconciled.
	c.interrupt("")
	return c, nil
}

func (c *Coordinator) save(items map[[2]string]any) error {
	if c.store == nil {
		return nil
	}
	records := make([]Record, 0, len(items))
	for key, value := range items {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		records = append(records, Record{Kind: key[0], ID: key[1], Data: data})
	}
	return c.store.Save(records...)
}

// The put helpers require c.mu to be held. Memory changes only if the save works.
func (c *Coordinator) putCommand(cmd command.Command) error {
	if err := c.save(map[[2]string]any{{"command", cmd.ID}: cmd}); err != nil {
		return err
	}
	c.commands[cmd.ID] = cmd
	return nil
}

func (c *Coordinator) putResult(cmd command.Command, result command.CommandResult) error {
	if err := c.save(map[[2]string]any{{"command", cmd.ID}: cmd, {"result", cmd.ID}: result}); err != nil {
		return err
	}
	c.commands[cmd.ID] = cmd
	c.results[cmd.ID] = result
	return nil
}

func (c *Coordinator) putDevice(d device.Device, capabilities []string) error {
	if err := c.save(map[[2]string]any{{"device", d.ID}: deviceRecord{d, capabilities, c.manifests[d.ID]}}); err != nil {
		return err
	}
	c.devices[d.ID] = d
	c.deviceCapabilities[d.ID] = capabilities
	return nil
}
