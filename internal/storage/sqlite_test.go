package storage

import (
	"path/filepath"
	"testing"
	"time"

	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/protocol"
)

func TestStateSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cc.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := coordinator.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RegisterDevice("d1", "pc", "linux"); err != nil {
		t.Fatal(err)
	}
	p, _ := command.Parser("system status --device d1")
	cmd, err := c.CreateCommand(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []command.CommandStatus{command.DISPATCHED, command.ACCEPTED} {
		if err := c.TransitionCommand(cmd.ID, s); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	result := protocol.CommandResult{CommandID: cmd.ID, Output: "ok", StartedAt: now, FinishedAt: now}
	if err := c.HandleCommandResult("d1", result); err != nil {
		t.Fatal(err)
	}
	store.Close()

	store, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, err = coordinator.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := c.GetCommandStatus(cmd.ID); s != command.SUCCEEDED {
		t.Fatal(s)
	}
	// The same result sent again after a restart is still accepted.
	if err := c.HandleCommandResult("d1", result); err != nil {
		t.Fatal(err)
	}
}

func TestPruneBackupAndVersion(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "cc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, _ := coordinator.Open(store)
	p, _ := command.Parser("system status --device d1")
	done, _ := c.CreateCommand(p)
	open, _ := c.CreateCommand(p)
	if err := c.CancelCommand(done.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Prune(time.Now().Add(time.Second)); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	copyPath := filepath.Join(dir, "copy.db")
	if err := store.Backup(copyPath); err != nil {
		t.Fatal(err)
	}
	backup, err := OpenStore(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	restored, _ := coordinator.Open(backup)
	if _, err := restored.GetCommand(open.ID); err != nil {
		t.Fatal("unfinished command lost", err)
	}
	if _, err := restored.GetCommand(done.ID); err == nil {
		t.Fatal("pruned command came back")
	}
	backup.db.Exec(`PRAGMA user_version = 99`)
	backup.Close()
	if _, err := OpenStore(copyPath); err == nil {
		t.Fatal("opened a newer database")
	}
}
