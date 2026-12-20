package command

import "errors"

var CommandRegistry = map[string][]string{
	"system":  {"status", "shutdown"},
	"process": {"list", "terminate"},
	"device":  {"list", "status"},
	"files":   {"search", "transfer"},
}

func ValidateCommand(command Command) (bool, error) {
	operations, exists := CommandRegistry[command.Domain]

	if !exists {
		return false, errors.New("unknown domain")
	}

	for _, operation := range operations {
		if operation == command.Operation {
			return true, nil
		}
	}

	return false, errors.New("unsupported operation")
}
