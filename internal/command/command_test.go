package command

import (
	"testing"
	"time"
)

func TestNewCommand(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		parsed  Command
		wantErr bool
	}{
		{
			name: "valid command",
			id:   "cmd-001",
			parsed: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options:      map[string]string{},
			},
			wantErr: false,
		},
		{
			name: "empty ID",
			id:   "",
			parsed: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options:      map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "whitespace ID",
			id:   "   ",
			parsed: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options:      map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "invalid command",
			id:   "cmd-002",
			parsed: Command{
				Domain:    "unknown",
				Operation: "status",
				Options:   map[string]string{},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewCommand(tt.id, tt.parsed)

			if (err != nil) != tt.wantErr {
				t.Fatalf("NewCommand() error = %v, wantErr %v",
					err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			if got.ID != tt.id {
				t.Errorf("ID = %q, want %q", got.ID, tt.id)
			}

			if got.Status != QUEUED {
				t.Errorf("Status = %q, want %q", got.Status, QUEUED)
			}

			if got.CreatedAt.IsZero() {
				t.Error("CreatedAt was not initialized")
			}

			if got.UpdatedAt.IsZero() {
				t.Error("UpdatedAt was not initialized")
			}

			if !got.CreatedAt.Equal(got.UpdatedAt) {
				t.Error("CreatedAt and UpdatedAt should be equal at creation")
			}
		})
	}
}

func TestNewCommandDoesNotModifyOriginal(t *testing.T) {
	parsed := Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	original := parsed

	_, err := NewCommand("cmd-003", parsed)

	if err != nil {
		t.Fatalf("NewCommand() unexpected error: %v", err)
	}

	if parsed.ID != original.ID {
		t.Errorf("original ID changed: got %q, want %q",
			parsed.ID, original.ID)
	}

	if parsed.Status != original.Status {
		t.Errorf("original Status changed: got %q, want %q",
			parsed.Status, original.Status)
	}

	if !parsed.CreatedAt.Equal(original.CreatedAt) {
		t.Error("original CreatedAt was modified")
	}

	if !parsed.UpdatedAt.Equal(original.UpdatedAt) {
		t.Error("original UpdatedAt was modified")
	}
}

func TestNewCommandTimestampOrder(t *testing.T) {
	parsed := Command{
		Domain:       "system",
		Operation:    "status",
		TargetDevice: "windows-main",
		Options:      map[string]string{},
	}

	before := time.Now()

	got, err := NewCommand("cmd-004", parsed)

	after := time.Now()

	if err != nil {
		t.Fatalf("NewCommand() unexpected error: %v", err)
	}

	if got.CreatedAt.Before(before) || got.CreatedAt.After(after) {
		t.Error("CreatedAt is outside expected creation time range")
	}
}
