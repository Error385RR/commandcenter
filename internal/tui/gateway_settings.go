package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"

	"commandcenter/internal/local"
)

type gatewaySettings struct {
	State  string `json:"state"`
	Socket string `json:"socket"`
	Listen string `json:"listen"`
	Origin string `json:"origin"`
}

func defaultGatewaySettings() gatewaySettings {
	return gatewaySettings{State: gatewayStateDefault(), Socket: local.DefaultSocket(), Listen: "127.0.0.1:8787", Origin: "http://localhost:8787"}
}

func validateGatewaySettings(settings gatewaySettings) error {
	if settings.State == "" || settings.Socket == "" {
		return errors.New("gateway state directory and Owner API socket are required")
	}
	if _, _, err := net.SplitHostPort(settings.Listen); err != nil {
		return fmt.Errorf("invalid gateway listen address: %w", err)
	}
	origin, err := url.Parse(settings.Origin)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") {
		return errors.New("allowed browser origin must be an http(s) origin without a path")
	}
	return nil
}

func gatewaySettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "commandcenter", "gateway.json"), nil
}

func loadGatewaySettings(path string) (gatewaySettings, error) {
	settings := defaultGatewaySettings()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return defaultGatewaySettings(), err
	}
	return settings, nil
}

func saveGatewaySettings(path string, settings gatewaySettings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gateway-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
