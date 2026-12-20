package command

import (
	"errors"
)

type Command struct {
	Domain       string
	Resource     string
	Operation    string
	TargetDevice string
	Options      map[string]string
}

func CommandVerifier(command Command) (bool, error) {

	if command.Domain == "" {
		return false, errors.New("missing domain")
	}

	if command.Operation == "" {
		return false, errors.New("missing operation")
	}

	for key, value := range command.Options {
		if key == "" {
			return false, errors.New("missing option key")
		}

		if value == "" {
			return false, errors.New("missing option value")
		}
	}

	return true, nil
}
