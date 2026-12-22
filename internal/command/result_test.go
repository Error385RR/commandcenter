package command

import (
	"testing"
	"time"
)

func TestCommandResultValidate(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name    string
		result  CommandResult
		wantErr bool
	}{
		{
			name: "valid result",
			result: CommandResult{
				CommandID:  "cmd-001",
				DeviceID:   "windows-main",
				Output:     "Process list retrieved",
				StartedAt:  now,
				FinishedAt: now.Add(time.Second),
			},
			wantErr: false,
		},
		{
			name: "empty command ID",
			result: CommandResult{
				CommandID:  "",
				DeviceID:   "windows-main",
				StartedAt:  now,
				FinishedAt: now.Add(time.Second),
			},
			wantErr: true,
		},
		{
			name: "empty device ID",
			result: CommandResult{
				CommandID:  "cmd-001",
				DeviceID:   "",
				StartedAt:  now,
				FinishedAt: now.Add(time.Second),
			},
			wantErr: true,
		},
		{
			name: "zero start time",
			result: CommandResult{
				CommandID:  "cmd-001",
				DeviceID:   "windows-main",
				FinishedAt: now,
			},
			wantErr: true,
		},
		{
			name: "zero finish time",
			result: CommandResult{
				CommandID: "cmd-001",
				DeviceID:  "windows-main",
				StartedAt: now,
			},
			wantErr: true,
		},
		{
			name: "finish time before start time",
			result: CommandResult{
				CommandID:  "cmd-001",
				DeviceID:   "windows-main",
				StartedAt:  now,
				FinishedAt: now.Add(-time.Second),
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.result.Validate()

			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v",
					err, tt.wantErr)
			}
		})
	}
}
