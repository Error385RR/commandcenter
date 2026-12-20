package command

import "testing"

func TestValidateCommand(t *testing.T) {
	tests := []struct {
		name      string
		command   Command
		wantValid bool
		wantErr   bool
	}{
		{
			name: "valid system command",
			command: Command{
				Domain:    "system",
				Operation: "status",
			},
			wantValid: true,
		},
		{
			name: "valid process command",
			command: Command{
				Domain:    "process",
				Operation: "list",
			},
			wantValid: true,
		},
		{
			name: "valid files command",
			command: Command{
				Domain:    "files",
				Operation: "search",
			},
			wantValid: true,
		},
		{
			name: "valid device command",
			command: Command{
				Domain:    "device",
				Operation: "status",
			},
			wantValid: true,
		},
		{
			name: "unknown domain",
			command: Command{
				Domain:    "unknown",
				Operation: "status",
			},
			wantErr: true,
		},
		{
			name: "unsupported operation",
			command: Command{
				Domain:    "system",
				Operation: "dance",
			},
			wantErr: true,
		},
		{
			name: "empty domain",
			command: Command{
				Domain:    "",
				Operation: "status",
			},
			wantErr: true,
		},
		{
			name: "empty operation",
			command: Command{
				Domain:    "system",
				Operation: "",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			valid, err := ValidateCommand(tt.command)

			if valid != tt.wantValid {
				t.Errorf("ValidateCommand() valid = %v, want %v", valid, tt.wantValid)
			}

			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateCommand() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
