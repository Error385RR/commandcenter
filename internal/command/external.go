package command

import (
	"errors"
	"strings"
)

// ParseRequest parses any command. Built-in "device" commands are checked
// against the registry. All others are External: the target's manifest decides
// whether they exist and which options they take.
func ParseRequest(input string) (Command, error) {
	tokens, err := Tokenizer(input)
	if err != nil {
		return Command{}, err
	}
	if len(tokens) < 2 {
		return Command{}, errors.New("incomplete command")
	}
	if tokens[0] == "device" {
		return Parser(input)
	}
	cmd := Command{Domain: tokens[0], Operation: tokens[1], Options: map[string]string{}, External: true}
	for i := 2; i < len(tokens); i += 2 {
		name, ok := strings.CutPrefix(tokens[i], "--")
		if !ok || name == "" {
			return cmd, errors.New("unexpected argument: " + tokens[i])
		}
		if i+1 >= len(tokens) || strings.HasPrefix(tokens[i+1], "--") {
			return cmd, errors.New("missing option value: " + name)
		}
		if _, dup := cmd.Options[name]; dup {
			return cmd, errors.New("duplicate option: " + name)
		}
		cmd.Options[name] = tokens[i+1]
	}
	cmd.TargetDevice = cmd.Options["device"]
	return cmd, cmd.Validate()
}
