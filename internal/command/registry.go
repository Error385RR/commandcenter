package command

import (
	"errors"

	"time"
)

type CommandStatus string
type Command struct {
	ID                string
	Domain            string
	Operation         string
	TargetDevice      string
	Options           map[string]string
	External          bool // defined by the target's manifest, not the registry
	Status            CommandStatus
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ExpiresAt         time.Time
	RejectionReason   string
	Progress          int
	ProgressMessage   string
	ProgressUpdatedAt time.Time
}

type CommandDefinition struct {
	RequiresDevice     bool
	RequiredOptions    []string
	RequiredCapability string
}

var commandRegistry = map[string]map[string]CommandDefinition{
	"system": {
		"status": {
			RequiresDevice:     true,
			RequiredCapability: "system.status",
		},
		"shutdown": {
			RequiresDevice:     true,
			RequiredCapability: "system.shutdown",
		},
	},
	"device": {
		"list": {
			RequiresDevice: false,
		},
		"status": {
			RequiresDevice:     true,
			RequiredCapability: "device.status",
		},
	},
	"process": {
		"list": {
			RequiresDevice:     true,
			RequiredCapability: "process.list",
		},
		"terminate": {
			RequiresDevice:     true,
			RequiredCapability: "process.terminate",
		},
	},

	"files": {
		"search": {
			RequiresDevice:     true,
			RequiredOptions:    []string{"path"},
			RequiredCapability: "files.search",
		},
		"transfer": {
			RequiresDevice:     true,
			RequiredOptions:    []string{"path"},
			RequiredCapability: "files.transfer",
		},
	},
}

func ValidateCommand(command Command) (bool, error) {
	commands, exists := commandRegistry[command.Domain]
	if !exists {
		return false, errors.New("unknown domain")
	}

	definition, operationexists := commands[command.Operation]
	if !operationexists {
		return false, errors.New("unsupported operation")
	}
	if definition.RequiresDevice && command.TargetDevice == "" {
		return false, errors.New("command requires a target device")
	}

	for _, option := range definition.RequiredOptions {
		if _, ok := command.Options[option]; !ok {
			return false, errors.New("required option missing: " + option)
		}
	}

	return true, nil
}

func GetCommandDefinition(domain, operation string) (CommandDefinition, bool) {
	domainRegister, domainExists := commandRegistry[domain]
	if !domainExists {
		return CommandDefinition{}, false
	}
	operationRegister, operationExists := domainRegister[operation]
	if !operationExists {
		return CommandDefinition{}, false
	}
	return operationRegister, true
}
