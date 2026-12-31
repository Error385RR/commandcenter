// Package service provides a common interface for operating CommandCenter
// services through the host's service manager.
package service

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type Spec struct {
	Name, Description   string
	User, Group         string
	SupplementaryGroups []string
	StateDir, RunDir    string
	LogDir              string
	Command             []string
	Coordinator         bool
}

type Manager interface {
	Name() string
	Install(Spec) error
	Start(string) error
	Stop(string) error
	Restart(string) error
	Status(string) error
	Logs(string) error
	Uninstall(string) error
}

func command(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func Detect() (Manager, error) {
	if selected := os.Getenv("CCCTL_SERVICE_MANAGER"); selected != "" {
		switch selected {
		case "systemd":
			if runtime.GOOS != "linux" {
				return nil, errors.New("systemd service management is only available on Linux")
			}
			return Systemd{}, nil
		case "runit":
			if runtime.GOOS != "linux" {
				return nil, errors.New("runit service management is only available on Linux")
			}
			return Runit{}, nil
		case "windows":
			return windowsManager()
		default:
			return nil, errors.New("CCCTL_SERVICE_MANAGER must be systemd, runit, or windows")
		}
	}
	if runtime.GOOS == "windows" {
		return windowsManager()
	}
	if _, err := exec.LookPath("sv"); err == nil {
		if _, err := os.Stat("/var/service"); err == nil {
			return Runit{}, nil
		}
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		return Systemd{}, nil
	}
	return nil, errors.New("no supported service manager found (systemd or runit)")
}

func serviceDir(name string) string { return filepath.Join("/etc/sv", name) }
