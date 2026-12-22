package command

import (
	"errors"
	"strings"
	"time"
)

func NewCommand(id string, parsed Command) (Command, error) {
	if strings.TrimSpace(id) == "" {
		return parsed, errors.New("invalid id")
	}

	if err := parsed.Validate(); err != nil {
		return parsed, err
	}

	parsed.ID = id
	parsed.Status = QUEUED
	parsed.CreatedAt = time.Now()
	parsed.UpdatedAt = parsed.CreatedAt
	return parsed, nil

}
