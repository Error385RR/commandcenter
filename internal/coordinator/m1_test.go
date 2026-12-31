package coordinator

import (
	"testing"
	"time"

	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/device"
	"commandcenter/internal/protocol"
)

func ready(t *testing.T, c *Coordinator, status device.DeviceStatus) command.Command {
	t.Helper()
	c.RegisterDevice("d1", "pc", "linux")
	c.RegisterCapability(capability.Capability{Name: "system.status", Description: "status"})
	c.AddDeviceCapability("d1", "system.status")
	c.UpdateDeviceStatus("d1", status)
	p, err := command.Parser("system status --device d1")
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := c.CreateCommand(p)
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestResultWithoutProgress(t *testing.T) {
	c := NewCoordinator()
	cmd := ready(t, c, device.ONLINE)
	if err := c.PrepareCommandDispatch(cmd.ID); err != nil {
		t.Fatal(err)
	}
	c.HandleCommandResponse("d1", protocol.CommandResponse{CommandID: cmd.ID, Accepted: true})
	now := time.Now()
	if err := c.HandleCommandResult("d1", protocol.CommandResult{CommandID: cmd.ID, StartedAt: now, FinishedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredNotDispatched(t *testing.T) {
	c := NewCoordinator()
	c.TTL = -time.Second
	cmd := ready(t, c, device.ONLINE)
	if err := c.PrepareCommandDispatch(cmd.ID); err == nil {
		t.Fatal("expired command dispatched")
	}
	if s, _ := c.GetCommandStatus(cmd.ID); s != command.EXPIRED {
		t.Fatal(s)
	}
}

func TestOfflinePolicy(t *testing.T) {
	for policy, want := range map[OfflinePolicy]command.CommandStatus{RejectOffline: command.REJECTED, QueueOffline: command.QUEUED} {
		c := NewCoordinator()
		c.Offline = policy
		cmd := ready(t, c, device.OFFLINE)
		c.PrepareCommandDispatch(cmd.ID)
		got, _ := c.GetCommand(cmd.ID)
		if got.Status != want {
			t.Fatal(policy, got.Status)
		}
		if want == command.REJECTED && got.RejectionReason == "" {
			t.Fatal("no reason")
		}
	}
}

func TestOptionsCopied(t *testing.T) {
	c := NewCoordinator()
	p, _ := command.Parser("system status --device d1")
	cmd, _ := c.CreateCommand(p)
	p.Options["device"] = "other"
	cmd.Options["device"] = "other"
	got, _ := c.GetCommand(cmd.ID)
	if got.Options["device"] != "d1" {
		t.Fatal(got.Options)
	}
}
