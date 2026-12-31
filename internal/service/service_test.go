package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunitRunScripts(t *testing.T) {
	s := Spec{
		User: "commandcenter", Group: "commandcenter",
		StateDir: "/var/lib/commandcenter", RunDir: "/run/commandcenter",
		LogDir: "/var/log/commandcenter/coordinator", Coordinator: true,
		Command: []string{"/usr/local/bin/ccctl", "coordinator", "-db", "/var/lib/a file/db.sqlite"},
	}
	run := RunitRun(s)
	for _, want := range []string{
		"export STATE_DIRECTORY='/var/lib/commandcenter'",
		"export RUNTIME_DIRECTORY='/run/commandcenter'",
		"exec chpst -u 'commandcenter:commandcenter' '/usr/local/bin/ccctl' 'coordinator' '-db' '/var/lib/a file/db.sqlite'",
	} {
		if !strings.Contains(run, want) {
			t.Fatalf("run script missing %q:\n%s", want, run)
		}
	}
	if !strings.Contains(RunitLogRun(s), "svlogd -tt '/var/log/commandcenter/coordinator'") {
		t.Fatal("log service does not start svlogd")
	}
}

func TestRunitPreservesSupplementarySocketGroup(t *testing.T) {
	s := Spec{User: "ccgateway", Group: "ccgateway", SupplementaryGroups: []string{"commandcenter"}, Command: []string{"ccctl", "gateway"}}
	run := RunitRun(s)
	if !strings.Contains(run, "chpst -u 'ccgateway:ccgateway:commandcenter'") {
		t.Fatalf("runit command drops supplementary group:\n%s", run)
	}
}
func TestDetectHonorsOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runit override is Linux-specific")
	}
	t.Setenv("CCCTL_SERVICE_MANAGER", "runit")
	m, err := Detect()
	if err != nil || m.Name() != "runit" {
		t.Fatalf("Detect() = %v, %v", m, err)
	}
	t.Setenv("CCCTL_SERVICE_MANAGER", "unknown")
	if _, err := Detect(); err == nil {
		t.Fatal("unknown manager override should fail")
	}
}

func TestDetectWindowsServiceManager(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows service manager is platform-specific")
	}
	t.Setenv("CCCTL_SERVICE_MANAGER", "windows")
	m, err := Detect()
	if err != nil || m.Name() != "windows" {
		t.Fatalf("Detect() = %v, %v", m, err)
	}
}
func TestRunitLifecycleKeepsPersistentData(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runit service symlinks require Linux")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "var", "service"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls []string
	r := Runit{Root: root}
	r.runCommand = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "install" {
			return os.MkdirAll(args[len(args)-1], 0o755)
		}
		return nil
	}
	s := Spec{
		Name: "commandcenter-coordinator", Description: "CommandCenter coordinator",
		User: "commandcenter", Group: "commandcenter",
		StateDir: "/var/lib/commandcenter", RunDir: "/run/commandcenter",
		LogDir: "/var/log/commandcenter/coordinator", Coordinator: true,
		Command: []string{"/usr/local/bin/ccctl", "coordinator"},
	}
	if err := r.Install(s); err != nil {
		t.Fatal(err)
	}
	runFile := filepath.Join(root, "etc", "sv", s.Name, "run")
	if info, err := os.Stat(runFile); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("runit run file is not executable: info=%v err=%v", info, err)
	}
	if err := r.Install(s); err != nil {
		t.Fatal(err)
	}
	for _, action := range []func(string) error{r.Start, r.Stop, r.Status, r.Restart, r.Logs} {
		if err := action(s.Name); err != nil {
			t.Fatal(err)
		}
	}
	dataFile := filepath.Join(root, "var", "lib", "commandcenter", "coordinator.db")
	if err := os.WriteFile(dataFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Uninstall(s.Name); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dataFile); err != nil || string(got) != "keep" {
		t.Fatalf("uninstall changed persistent data: %q, %v", got, err)
	}
	if _, err := os.Stat(runFile); !os.IsNotExist(err) {
		t.Fatalf("service definition remains after uninstall: %v", err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"sv up", "sv restart", "sv down", "tail -n 100 -F"} {
		if !strings.Contains(joined, want) {
			t.Fatal(fmt.Sprintf("missing %q in manager calls:\n%s", want, joined))
		}
	}
}
