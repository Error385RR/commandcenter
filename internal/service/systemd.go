package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Systemd struct{}

var _ Manager = Systemd{}

func (Systemd) Name() string { return "systemd" }

func SystemdUnit(s Spec) string {
	command := make([]string, len(s.Command))
	for i, arg := range s.Command {
		q := strconv.Quote(arg)
		q = strings.ReplaceAll(q, "%", "%%")
		q = strings.ReplaceAll(q, "$", "$$")
		command[i] = q
	}
	var extra string
	if s.Coordinator {
		extra = "RuntimeDirectory=commandcenter\nRuntimeDirectoryMode=0750\n"
	}
	if len(s.SupplementaryGroups) > 0 {
		extra += "SupplementaryGroups=" + strings.Join(s.SupplementaryGroups, " ") + "\n"
	}
	return fmt.Sprintf(`[Unit]
Description=%s
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=%s
User=%s
Group=%s
StateDirectory=%s
StateDirectoryMode=0700
%sRestart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=read-only

[Install]
WantedBy=multi-user.target
`, s.Description, strings.Join(command, " "), s.User, s.Group, filepath.Base(s.StateDir), extra)
}

func (Systemd) Install(s Spec) error {
	path := filepath.Join("/etc/systemd/system", s.Name+".service")
	if err := os.WriteFile(path, []byte(SystemdUnit(s)), 0o644); err != nil {
		return err
	}
	if err := command("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := command("systemctl", "enable", s.Name+".service"); err != nil {
		return err
	}
	return command("systemctl", "restart", s.Name+".service")
}

func (Systemd) Start(name string) error   { return command("systemctl", "start", name+".service") }
func (Systemd) Stop(name string) error    { return command("systemctl", "stop", name+".service") }
func (Systemd) Restart(name string) error { return command("systemctl", "restart", name+".service") }
func (Systemd) Status(name string) error {
	return command("systemctl", "status", "--no-pager", name+".service")
}
func (Systemd) Logs(name string) error { return command("journalctl", "-u", name+".service", "-f") }
func (Systemd) Uninstall(name string) error {
	unit := name + ".service"
	if err := command("systemctl", "disable", "--now", unit); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join("/etc/systemd/system", unit)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return command("systemctl", "daemon-reload")
}
