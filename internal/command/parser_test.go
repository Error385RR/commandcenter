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
		expectedTarget string
		expectedOpts   map[string]string
		wantErr        bool
	}{
		{
			name:           "basic command",
			input:          "system status --device windows-main",
			expectedDomain: "system",
			expectedOp:     "status",
			expectedTarget: "windows-main",
			expectedOpts: map[string]string{
				"device": "windows-main",
			},
		},
		{
			name:           "command with device",
			input:          "process list --device linux-laptop",
			expectedDomain: "process",
			expectedOp:     "list",
			expectedTarget: "linux-laptop",
			expectedOpts: map[string]string{
				"device": "linux-laptop",
			},
		},
		{
			name:           "multiple options",
			input:          `files search --device windows-main --path "D:\My Projects"`,
			expectedDomain: "files",
			expectedOp:     "search",
			expectedTarget: "windows-main",
			expectedOpts: map[string]string{
				"device": "windows-main",
				"path":   `D:\My Projects`,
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
			input:   "system status --",
			wantErr: true,
		},
		{
			name:    "missing option value",
			input:   "system status --device",
			wantErr: true,
		},
		{
			name:    "option followed by another option",
			input:   "system status --device --path",
			wantErr: true,
		},
		{
			name:    "duplicate option",
			input:   "system status --device windows-main --device linux-laptop",
			wantErr: true,
		},
		{
			name:    "unknown domain",
			input:   "unknown status --device windows-main",
			wantErr: true,
		},
		{
			name:    "unsupported operation",
			input:   "system restart --device windows-main",
			wantErr: true,
		},
		{
			name:    "unclosed quotation",
			input:   `files search --device windows-main --path "D:\My Projects`,
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parser(test.input)

			if (err != nil) != test.wantErr {
				t.Fatalf("Parser() error = %v, wantErr %v", err, test.wantErr)
			}

			if test.wantErr {
				return
			}

			if got.Domain != test.expectedDomain {
				t.Errorf("Domain = %q, want %q", got.Domain, test.expectedDomain)
			}

			if got.Operation != test.expectedOp {
				t.Errorf("Operation = %q, want %q", got.Operation, test.expectedOp)
			}

			if got.TargetDevice != test.expectedTarget {
				t.Errorf("TargetDevice = %q, want %q", got.TargetDevice, test.expectedTarget)
			}

			if len(got.Options) != len(test.expectedOpts) {
				t.Errorf("Options length = %d, want %d", len(got.Options), len(test.expectedOpts))
			}

			for key, expectedValue := range test.expectedOpts {
				if gotValue, exists := got.Options[key]; !exists || gotValue != expectedValue {
					t.Errorf("Options[%q] = %q, want %q", key, gotValue, expectedValue)
				}
			}
		})
	}
}
