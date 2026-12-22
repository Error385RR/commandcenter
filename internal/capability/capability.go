package capability

import (
	"errors"
	"slices"

	"strings"
)

type Capability struct {
	Name        string
	Description string
	Parameters  []string
}

func NewCapability(name, description string, parameters []string) (Capability, error) {
	cb := Capability{
		Name:        name,
		Description: description,
		Parameters:  slices.Clone(parameters),
	}
	if err := cb.Validate(); err != nil {
		return Capability{}, err
	}
	return cb, nil

}

func (cb *Capability) Validate() error {
	if strings.TrimSpace(cb.Name) == "" {
		return errors.New("empty capability name")
	}
	if strings.TrimSpace(cb.Description) == "" {
		return errors.New("empty capability description")
	}
	removedWhitespaces := []string{}
	for _, parameter := range cb.Parameters {
		parameter := strings.TrimSpace(parameter)
		if parameter == "" {
			return errors.New("empty parameter string")
		}
		removedWhitespaces = append(removedWhitespaces, parameter)
	}
	if exists := HasDuplicates(removedWhitespaces); exists {
		return errors.New("has duplicate parameters")
	}

	return nil
}
func HasDuplicates[T comparable](items []T) bool {
	seen := make(map[T]struct{}, len(items))
	for _, item := range items {
		if _, exists := seen[item]; exists {
			return true
		}
		seen[item] = struct{}{}
	}
	return false
}
