package capability

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Risk is the agent's own claim about what a capability can do.
type Risk string

const (
	Read        Risk = "read"
	Change      Risk = "change"
	Destructive Risk = "destructive"
)

type Option struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// Manifest is an agent's description of one capability.
type Manifest struct {
	Name        string   `json:"name"`
	Version     int      `json:"version"`
	Description string   `json:"description"`
	Risk        Risk     `json:"risk"`
	Options     []Option `json:"options,omitempty"`
	Digest      string   `json:"digest,omitempty"` // of a plugin's program
}

// Hash identifies a definition, so a changed one needs a new grant.
func (m Manifest) Hash() string {
	data, _ := json.Marshal(m)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var (
	capabilityName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}\.[a-z][a-z0-9_]{0,31}$`)
	optionName     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

// ValidateManifests checks everything an agent sends, since it is untrusted.
func ValidateManifests(list []Manifest) error {
	if len(list) > 50 {
		return errors.New("too many capabilities")
	}
	seen := map[string]bool{}
	for _, m := range list {
		switch {
		case !capabilityName.MatchString(m.Name) || strings.HasPrefix(m.Name, "device."):
			return fmt.Errorf("invalid or reserved capability name: %q", m.Name)
		case seen[m.Name]:
			return fmt.Errorf("duplicate capability: %s", m.Name)
		case m.Version < 1 || strings.TrimSpace(m.Description) == "" || len(m.Description) > 200:
			return fmt.Errorf("%s: needs a version and a short description", m.Name)
		case m.Risk != Read && m.Risk != Change && m.Risk != Destructive:
			return fmt.Errorf("%s: unknown risk %q", m.Name, m.Risk)
		case len(m.Options) > 20:
			return fmt.Errorf("%s: too many options", m.Name)
		}
		seen[m.Name] = true
		options := map[string]bool{"device": true} // reserved for targeting
		for _, o := range m.Options {
			if !optionName.MatchString(o.Name) || options[o.Name] {
				return fmt.Errorf("%s: invalid, duplicate or reserved option %q", m.Name, o.Name)
			}
			options[o.Name] = true
		}
	}
	return nil
}

// Check validates a command's options against the definition.
func (m Manifest) Check(options map[string]string) error {
	known := map[string]bool{"device": true}
	for _, o := range m.Options {
		known[o.Name] = true
		if o.Required && options[o.Name] == "" {
			return errors.New("required option missing: " + o.Name)
		}
	}
	for name := range options {
		if !known[name] {
			return errors.New("unknown option: " + name)
		}
	}
	return nil
}
