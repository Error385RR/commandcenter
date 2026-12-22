package command

import (
	"testing"
)

func TestValidateCommand(t *testing.T) {
	tests := []struct {
		name      string
		command   Command
		wantValid bool
		wantError bool
	}{
		{
			name: "device required but missing",
			command: Command{
				Domain:    "system",
				Operation: "status",
			},
			wantValid: false,
			wantError: true,
		},
		{
			name: "device required and provided",
			command: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
			},
			wantValid: true,
			wantError: false,
		},
		{
			name: "device not required",
			command: Command{
				Domain:    "device",
				Operation: "list",
			},
			wantValid: true,
			wantError: false,
		},
		{
			name: "required option provided",
			command: Command{
				Domain:       "files",
				Operation:    "search",
				TargetDevice: "windows-main",
				Options:      map[string]string{"path": "D:/Projects"},
			},
			wantValid: true,
			wantError: false,
		},
		{
			name: "required option missing",
			command: Command{
				Domain:       "files",
				Operation:    "search",
				TargetDevice: "windows-main",
			},
			wantValid: false,
			wantError: true,
		},
		{
			name: "Optional options unaffected",
			command: Command{
				Domain:       "system",
				Operation:    "status",
				TargetDevice: "windows-main",
			},
			wantValid: true,
			wantError: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotValid, err := ValidateCommand(test.command)

			if gotValid != test.wantValid {
				t.Errorf("expected valid=%v, got %v", test.wantValid, gotValid)
			}

			if (err != nil) != test.wantError {
				t.Errorf("expected error=%v, got error=%v", test.wantError, err)
			}
		})
	}
}
