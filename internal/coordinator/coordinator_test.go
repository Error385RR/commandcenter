package coordinator

import (
	"commandcenter/internal/command"
	"testing"
)

func TestNewCoordinator(t *testing.T) {
	c := NewCoordinator()

	if c == nil {
		t.Fatal("NewCoordinator() returned nil")
	}

	if c.commands == nil {
		t.Fatal("commands map was not initialized")
	}
}

func TestCreateCommand(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	got, err := c.CreateCommand(parsed)

	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	if got.ID == "" {
		t.Error("command ID was not generated")
	}

	if got.Status != command.QUEUED {
		t.Errorf("command status = %q, want %q", got.Status, command.QUEUED)
	}

	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt was not initialized")
	}

	if got.UpdatedAt.IsZero() {
		t.Error("UpdatedAt was not initialized")
	}

	stored, exists := c.commands[got.ID]
	if !exists {
		t.Fatal("command was not stored in coordinator")
	}

	if stored.ID != got.ID {
		t.Errorf("stored ID = %q, want %q", stored.ID, got.ID)
	}
}

func TestCreateCommandInvalid(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:    "unknown",
		Operation: "status",
		Options:   map[string]string{},
	}

	_, err := c.CreateCommand(parsed)

	if err == nil {
		t.Fatal("CreateCommand() expected an error for invalid command")
	}

	if len(c.commands) != 0 {
		t.Errorf("commands map contains %d entries, want 0", len(c.commands))
	}
}

func TestGetCommand(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	created, err := c.CreateCommand(parsed)
	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	got, err := c.GetCommand(created.ID)

	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	if got.ID != created.ID {
		t.Errorf("retrieved ID = %q, want %q", got.ID, created.ID)
	}

	if got.Domain != created.Domain {
		t.Errorf("retrieved domain = %q, want %q", got.Domain, created.Domain)
	}

	if got.Operation != created.Operation {
		t.Errorf("retrieved operation = %q, want %q", got.Operation, created.Operation)
	}
}

func TestGetCommandNotFound(t *testing.T) {
	c := NewCoordinator()

	_, err := c.GetCommand("nonexistent-id")

	if err == nil {
		t.Fatal("GetCommand() expected an error for nonexistent command")
	}
}

func TestGetCommandReturnsCopy(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	created, err := c.CreateCommand(parsed)
	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	retrieved, err := c.GetCommand(created.ID)
	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	retrieved.Status = command.RUNNING

	stored, err := c.GetCommand(created.ID)
	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	if stored.Status != command.QUEUED {
		t.Errorf("stored status changed to %q, want %q",
			stored.Status, command.QUEUED)
	}
}
func TestTransitionCommand(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	created, err := c.CreateCommand(parsed)
	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	err = c.TransitionCommand(created.ID, command.DISPATCHED)
	if err != nil {
		t.Fatalf("TransitionCommand() unexpected error: %v", err)
	}

	got, err := c.GetCommand(created.ID)
	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	if got.Status != command.DISPATCHED {
		t.Errorf("Status = %q, want %q", got.Status, command.DISPATCHED)
	}
}

func TestTransitionCommandInvalidTransition(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	created, err := c.CreateCommand(parsed)
	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	originalUpdatedAt := created.UpdatedAt

	err = c.TransitionCommand(created.ID, command.RUNNING)
	if err == nil {
		t.Fatal("TransitionCommand() expected an error for invalid transition")
	}

	got, err := c.GetCommand(created.ID)
	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	if got.Status != command.QUEUED {
		t.Errorf("Status = %q, want %q", got.Status, command.QUEUED)
	}

	if !got.UpdatedAt.Equal(originalUpdatedAt) {
		t.Error("UpdatedAt changed after failed transition")
	}
}

func TestTransitionCommandNotFound(t *testing.T) {
	c := NewCoordinator()

	err := c.TransitionCommand("nonexistent-id", command.DISPATCHED)

	if err == nil {
		t.Fatal("TransitionCommand() expected an error for nonexistent command")
	}
}

func TestTransitionCommandUpdatesTimestamp(t *testing.T) {
	c := NewCoordinator()

	parsed := command.Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	created, err := c.CreateCommand(parsed)
	if err != nil {
		t.Fatalf("CreateCommand() unexpected error: %v", err)
	}

	originalUpdatedAt := created.UpdatedAt

	err = c.TransitionCommand(created.ID, command.DISPATCHED)
	if err != nil {
		t.Fatalf("TransitionCommand() unexpected error: %v", err)
	}

	got, err := c.GetCommand(created.ID)
	if err != nil {
		t.Fatalf("GetCommand() unexpected error: %v", err)
	}

	if got.UpdatedAt.Before(originalUpdatedAt) {
		t.Error("UpdatedAt moved backwards")
	}
}
