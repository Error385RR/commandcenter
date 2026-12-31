package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Runit struct {
	Root       string
	runCommand func(string, ...string) error
}

var _ Manager = Runit{}

func (Runit) Name() string { return "runit" }

func (r Runit) path(path string) string {
	if r.Root == "" {
		return path
	}
	return filepath.Join(r.Root, strings.TrimLeft(path, "/\\"))
}

func (r Runit) run(name string, args ...string) error {
	if r.runCommand != nil {
		return r.runCommand(name, args...)
	}
	return command(name, args...)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func RunitRun(s Spec) string {
	args := make([]string, len(s.Command))
	for i, arg := range s.Command {
		args[i] = shellQuote(arg)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	if s.Coordinator {
		b.WriteString("install -d -m 0750 -o " + shellQuote(s.User) + " -g " + shellQuote(s.Group) + " " + shellQuote(s.RunDir) + "\n")
		b.WriteString("export STATE_DIRECTORY=" + shellQuote(s.StateDir) + "\n")
		b.WriteString("export RUNTIME_DIRECTORY=" + shellQuote(s.RunDir) + "\n")
	}
	identity := s.User + ":" + s.Group
	if len(s.SupplementaryGroups) > 0 {
		identity += ":" + strings.Join(s.SupplementaryGroups, ":")
	}
	b.WriteString("exec chpst -u " + shellQuote(identity) + " ")
	b.WriteString(strings.Join(args, " ") + "\n")
	return b.String()
}

func RunitLogRun(s Spec) string {
	return fmt.Sprintf("#!/bin/sh\nexec chpst -u %s svlogd -tt %s\n", shellQuote(s.User+":"+s.Group), shellQuote(s.LogDir))
}

func (r Runit) Install(s Spec) error {
	if err := r.run("install", "-d", "-m", "0700", "-o", s.User, "-g", s.Group, r.path(s.StateDir)); err != nil {
		return err
	}
	if s.LogDir != "" {
		if err := r.run("install", "-d", "-m", "0750", "-o", s.User, "-g", s.Group, r.path(s.LogDir)); err != nil {
			return err
		}
	}
	dir := r.path(serviceDir(s.Name))
	if err := os.MkdirAll(filepath.Join(dir, "log"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "run"), []byte(RunitRun(s)), 0o755); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(dir, "run"), 0o755); err != nil {
		return err
	}
	if s.LogDir != "" {
		if err := os.WriteFile(filepath.Join(dir, "log", "run"), []byte(RunitLogRun(s)), 0o755); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(dir, "log", "run"), 0o755); err != nil {
			return err
		}
	}
	link := r.path(filepath.Join("/var/service", s.Name))
	existing := false
	if target, err := os.Readlink(link); err == nil {
		existing = true
		if filepath.Clean(target) != filepath.Clean(dir) {
			return fmt.Errorf("%s already links to a different service directory", link)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else if err := os.Symlink(dir, link); err != nil {
		return err
	}
	if existing {
		return r.run("sv", "restart", link)
	}
	return r.run("sv", "up", link)
}

func (r Runit) Start(name string) error {
	return r.run("sv", "up", r.path(filepath.Join("/var/service", name)))
}
func (r Runit) Stop(name string) error {
	return r.run("sv", "down", r.path(filepath.Join("/var/service", name)))
}
func (r Runit) Restart(name string) error {
	return r.run("sv", "restart", r.path(filepath.Join("/var/service", name)))
}
func (r Runit) Status(name string) error {
	return r.run("sv", "status", r.path(filepath.Join("/var/service", name)))
}
func (r Runit) Logs(name string) error {
	path := filepath.Join("/var/log/commandcenter", strings.TrimPrefix(name, "commandcenter-"), "current")
	return r.run("tail", "-n", "100", "-F", r.path(path))
}
func (r Runit) Uninstall(name string) error {
	link := r.path(filepath.Join("/var/service", name))
	if err := r.run("sv", "down", link); err != nil {
		return err
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(r.path(serviceDir(name)))
}
