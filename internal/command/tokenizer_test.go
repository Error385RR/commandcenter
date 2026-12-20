package command

import (
	"reflect"
	"testing"
)

func TestTokenizer(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
		wantErr  bool
	}{
		{
			name:     "basic command",
			input:    "system status",
			expected: []string{"system", "status"},
		},
		{
			name:     "multiple spaces",
			input:    "system    status",
			expected: []string{"system", "status"},
		},
		{
			name:     "quoted argument",
			input:    `files search --path "D:\My Projects"`,
			expected: []string{"files", "search", "--path", `D:\My Projects`},
		},
		{
			name:     "quoted argument with tabs and spaces",
			input:    "files search --path \"My\tProject Folder\"",
			expected: []string{"files", "search", "--path", "My\tProject Folder"},
		},
		{
			name:     "leading and trailing whitespace",
			input:    "  system status  ",
			expected: []string{"system", "status"},
		},
		{
			name:     "empty input",
			input:    "",
			expected: []string{},
		},
		{
			name:     "unclosed quote",
			input:    `files search --path "D:\My Projects`,
			expected: []string{"files", "search", "--path"},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Tokenizer(tt.input)

			if (err != nil) != tt.wantErr {
				t.Fatalf("Tokenizer() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("Tokenizer() = %#v, want %#v", got, tt.expected)
			}
		})
	}
}
