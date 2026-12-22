package command

import "testing"

func TestCanTransition(t *testing.T) {
	tests := []struct {
		name string
		from CommandStatus
		to   CommandStatus
		want bool
	}{
		// Valid transitions
		{"queued to dispatched", QUEUED, DISPATCHED, true},
		{"queued to cancelled", QUEUED, CANCELLED, true},
		{"queued to expired", QUEUED, EXPIRED, true},
		{"queued to rejected", QUEUED, REJECTED, true},
		{"dispatched to accepted", DISPATCHED, ACCEPTED, true},
		{"dispatched to rejected", DISPATCHED, REJECTED, true},
		{"dispatched to failed", DISPATCHED, FAILED, true},
		{"accepted to running", ACCEPTED, RUNNING, true},
		{"accepted to failed", ACCEPTED, FAILED, true},
		{"running to succeeded", RUNNING, SUCCEEDED, true},
		{"running to failed", RUNNING, FAILED, true},
		{"running to recovering", RUNNING, RECOVERING, true},
		{"recovering to running", RECOVERING, RUNNING, true},
		{"recovering to succeeded", RECOVERING, SUCCEEDED, true},
		{"recovering to failed", RECOVERING, FAILED, true},

		// Invalid transitions
		{"queued to running", QUEUED, RUNNING, false},
		{"dispatched to succeeded", DISPATCHED, SUCCEEDED, false},
		{"accepted to queued", ACCEPTED, QUEUED, false},
		{"running to dispatched", RUNNING, DISPATCHED, false},
		{"recovering to cancelled", RECOVERING, CANCELLED, false},

		// Same-state transitions
		{"queued to queued", QUEUED, QUEUED, false},
		{"running to running", RUNNING, RUNNING, false},

		// Terminal states
		{"succeeded to running", SUCCEEDED, RUNNING, false},
		{"failed to queued", FAILED, QUEUED, false},
		{"expired to dispatched", EXPIRED, DISPATCHED, false},
		{"cancelled to running", CANCELLED, RUNNING, false},
		{"rejected to accepted", REJECTED, ACCEPTED, false},

		// Unknown statuses
		{"unknown source", CommandStatus("UNKNOWN"), QUEUED, false},
		{"unknown destination", QUEUED, CommandStatus("UNKNOWN"), false},
		{"both unknown", CommandStatus("UNKNOWN"), CommandStatus("INVALID"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CanTransition(tt.from, tt.to)

			if got != tt.want {
				t.Errorf("CanTransition(%q, %q) = %v, want %v",
					tt.from, tt.to, got, tt.want)
			}
		})
	}
}

func TestGetTransitions(t *testing.T) {
	transitions := GetTransitions()

	if len(transitions) != len(allowedTransitions) {
		t.Fatalf("GetTransitions() returned %d entries, want %d",
			len(transitions), len(allowedTransitions))
	}

	for status, expected := range allowedTransitions {
		got, exists := transitions[status]

		if !exists {
			t.Errorf("GetTransitions() missing status %q", status)
			continue
		}

		if len(got) != len(expected) {
			t.Errorf("GetTransitions()[%q] has %d transitions, want %d",
				status, len(got), len(expected))
			continue
		}

		for _, next := range expected {
			found := false

			for _, actual := range got {
				if actual == next {
					found = true
					break
				}
			}

			if !found {
				t.Errorf("GetTransitions()[%q] missing transition %q",
					status, next)
			}
		}
	}
}

func TestGetTransitionsReturnsIndependentCopy(t *testing.T) {
	transitions := GetTransitions()

	// Modify an existing entry.
	transitions[QUEUED][0] = SUCCEEDED

	if CanTransition(QUEUED, SUCCEEDED) {
		t.Error("modifying returned slice affected original transition rules")
	}

	// Add a new map entry.
	transitions[SUCCEEDED] = []CommandStatus{RUNNING}

	if CanTransition(SUCCEEDED, RUNNING) {
		t.Error("adding returned map entry affected original transition rules")
	}

	// Remove an existing map entry.
	delete(transitions, QUEUED)

	if !CanTransition(QUEUED, DISPATCHED) {
		t.Error("deleting returned map entry affected original transition rules")
	}
}
func TestTransitionTo(t *testing.T) {
	tests := []struct {
		name       string
		initial    CommandStatus
		next       CommandStatus
		wantStatus CommandStatus
		wantErr    bool
	}{
		{
			name:       "valid transition",
			initial:    QUEUED,
			next:       DISPATCHED,
			wantStatus: DISPATCHED,
			wantErr:    false,
		},
		{
			name:       "invalid transition",
			initial:    QUEUED,
			next:       SUCCEEDED,
			wantStatus: QUEUED,
			wantErr:    true,
		},
		{
			name:       "terminal state transition",
			initial:    SUCCEEDED,
			next:       RUNNING,
			wantStatus: SUCCEEDED,
			wantErr:    true,
		},
		{
			name:       "same state transition",
			initial:    QUEUED,
			next:       QUEUED,
			wantStatus: QUEUED,
			wantErr:    true,
		},
		{
			name:       "unknown destination",
			initial:    QUEUED,
			next:       CommandStatus("UNKNOWN"),
			wantStatus: QUEUED,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command := Command{
				Status: tt.initial,
			}

			err := command.TransitionTo(tt.next)

			if (err != nil) != tt.wantErr {
				t.Fatalf("TransitionTo() error = %v, wantErr %v",
					err, tt.wantErr)
			}

			if command.Status != tt.wantStatus {
				t.Errorf("TransitionTo() status = %q, want %q",
					command.Status, tt.wantStatus)
			}
		})
	}
}
func TestCommandValidate(t *testing.T) {
	tests := []struct {
		name    string
		command Command
		wantErr bool
	}{
		{
			name: "valid command",
			command: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options:      map[string]string{},
			},
			wantErr: false,
		},
		{
			name: "missing domain",
			command: Command{
				Operation: "status",
				Options:   map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "missing operation",
			command: Command{
				Domain:  "system",
				Options: map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "unknown domain",
			command: Command{
				Domain:    "unknown",
				Operation: "status",
				Options:   map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "unsupported operation",
			command: Command{
				Domain:    "system",
				Operation: "unknown",
				Options:   map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "missing required device",
			command: Command{
				Domain:    "system",
				Operation: "status",
				Options:   map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "missing required option",
			command: Command{
				Domain:       "files",
				Operation:    "search",
				TargetDevice: "windows-main",
				Options:      map[string]string{},
			},
			wantErr: true,
		},
		{
			name: "empty option key",
			command: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options: map[string]string{
					"": "value",
				},
			},
			wantErr: true,
		},
		{
			name: "empty option value",
			command: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
				Options: map[string]string{
					"test": "",
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.command.Validate()

			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v",
					err, tt.wantErr)
			}
		})
	}
}
