package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	"commandcenter/internal/discovery"
	"commandcenter/internal/identity"
)

// Config is what an agent keeps between runs. URL is empty when the coordinator
// is found by discovery.
type Config struct {
	CA   string
	Port int
	URL  string `json:",omitempty"`
}

// JoinString packs everything an agent needs to pair into one value.
func JoinString(ca, token string, port int) string {
	data, _ := json.Marshal(joinData{ca, token, port})
	return base64.RawURLEncoding.EncodeToString(data)
}

type joinData struct {
	CA, Token string
	Port      int
}

func ParseJoin(s string) (Config, string, error) {
	var j joinData
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(data, &j)
	}
	if err != nil || len(j.CA) != 64 || j.Token == "" || j.Port < 1 || j.Port > 65535 {
		return Config{}, "", errors.New("invalid join string")
	}
	return Config{CA: j.CA, Port: j.Port}, j.Token, nil
}

func (c Config) Save(dir string) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "agent.json"), data, 0o600)
}

func LoadConfig(dir string) (Config, error) {
	var c Config
	data, err := os.ReadFile(filepath.Join(dir, "agent.json"))
	if err != nil {
		return c, errors.New("not paired yet: run with -join")
	}
	return c, json.Unmarshal(data, &c)
}

// Wait calls Locate until it succeeds or ctx ends.
func (c Config) Wait(ctx context.Context, every time.Duration, logf func(string, ...any)) (string, error) {
	for attempt := 0; ; attempt++ {
		url, err := c.Locate(ctx)
		if err == nil {
			return url, nil
		}
		if attempt%30 == 0 { // do not flood the log
			logf("%v; still trying", err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(every):
		}
	}
}

// Locate returns the configured URL, or the first discovered address that proves
// it holds the pinned CA.
func (c Config) Locate(ctx context.Context) (string, error) {
	if c.URL != "" {
		return c.URL, nil
	}
	found, err := discovery.Find(ctx, discovery.Targets(), c.Port, c.CA)
	if err != nil {
		return "", err
	}
	for _, addr := range found {
		if verify(ctx, addr, c.CA) == nil {
			return "https://" + addr, nil
		}
	}
	return "", errors.New("no coordinator found; check the network or pass -url")
}

func verify(ctx context.Context, addr, ca string) error {
	d := tlsDialer(identity.PinnedConfig(ca, identity.ServerName))
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.(net.Conn).Close()
}
