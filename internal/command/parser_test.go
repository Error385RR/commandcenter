package command

import (
	"testing"
)

func TestParser(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedDomain string
		expectedOp     string
		expectedDevice string
		expectedOpts   map[string]string
		wantErr        bool
	}{
		{
			name:           "basic command",
			input:          "system status",
			expectedDomain: "system",
			expectedOp:     "status",
			expectedOpts:   map[string]string{},
		},
		{
			name:           "command with device",
			input:          "system status --device windows-main",
			expectedDomain: "system",
			expectedOp:     "status",
			expectedDevice: "windows-main",
			expectedOpts: map[string]string{
				"device": "windows-main",
			},
		},
		{
			name:           "multiple options",
			input:          "files search --device windows-main --path projects",
			expectedDomain: "files",
			expectedOp:     "search",
			expectedDevice: "windows-main",
			expectedOpts: map[string]string{
				"device": "windows-main",
				"path":   "projects",
			},
		},
		{
			name:    "incomplete command",
			input:   "system",
			wantErr: true,
		},
		{
			name:    "unexpected argument",
			input:   "system status unexpected",
			wantErr: true,
		},
		{
			name:    "empty option name",
			input:   "system status -- value",
			wantErr: true,
		},
		{
			name:    "missing option value",
			input:   "system status --device",
			wantErr: true,
		},
		{
			name:    "option followed by another option",
			input:   "system status --device --path projects",
			wantErr: true,
		},
		{
			name:    "duplicate option",
			input:   "system status --device windows-main --device linux-laptop",
			wantErr: true,
		},
		{
			name:    "unknown domain",
			input:   "unknown status",
			wantErr: true,
		},
		{
			name:    "unsupported operation",
			input:   "system dance",
			wantErr: true,
		},
		{
			name:    "unclosed quotation",
			input:   `files search --path "unfinished`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parser(tt.input)

			if (err != nil) != tt.wantErr {
				t.Fatalf("Parser() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			if got.Domain != tt.expectedDomain {
				t.Errorf("Domain = %q, want %q", got.Domain, tt.expectedDomain)
			}

			if got.Operation != tt.expectedOp {
				t.Errorf("Operation = %q, want %q", got.Operation, tt.expectedOp)
			}

			if got.TargetDevice != tt.expectedDevice {
				t.Errorf("TargetDevice = %q, want %q", got.TargetDevice, tt.expectedDevice)
			}

			if len(got.Options) != len(tt.expectedOpts) {
				t.Fatalf("Options length = %d, want %d", len(got.Options), len(tt.expectedOpts))
			}

			for key, expectedValue := range tt.expectedOpts {
				if got.Options[key] != expectedValue {
					t.Errorf("Options[%q] = %q, want %q", key, got.Options[key], expectedValue)
				}
			}
		})
	}
}
