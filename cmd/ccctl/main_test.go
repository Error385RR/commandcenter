package main

import (
	"os"
	"runtime"
	"strings"
	"testing"

	servicemgr "commandcenter/internal/service"
)

func TestUnits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("systemd units are Linux-specific")
	}
	c := servicemgr.SystemdUnit(spec("coordinator", "", ""))
	a := servicemgr.SystemdUnit(spec("agent", `/srv/my files/$HOME/100%`, ""))
	for _, u := range []string{c, a} {
		if strings.Contains(u, "User=root") || !strings.Contains(u, "NoNewPrivileges=true") {
			t.Fatal(u)
		}
	}
	if !strings.Contains(a, `"/srv/my files/$$HOME/100%%"`) || strings.Contains(a, "RuntimeDirectory") {
		t.Fatal(a)
	}
	if !strings.Contains(c, `ExecStart="/usr/local/bin/ccctl" "coordinator"`) || !strings.Contains(a, `ExecStart="/usr/local/bin/ccctl" "agent"`) {
		t.Fatal("service units must use the unified executable")
	}
}

func TestGatewayUnitUsesSavedServiceOptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("systemd units are Linux-specific")
	}
	unit := servicemgr.SystemdUnit(spec("gateway", "", "", "/var/lib/gateway-state", "/run/commandcenter/owner.sock", "127.0.0.1:9090", "https://cc.example"))
	for _, want := range []string{
		"User=ccgateway",
		"Group=ccgateway",
		"SupplementaryGroups=commandcenter",
		`"gateway" "run" "-state" "/var/lib/gateway-state"`,
		`"-socket" "/run/commandcenter/owner.sock"`,
		`"-listen" "127.0.0.1:9090"`,
		`"-origin" "https://cc.example"`,
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("gateway unit missing %q:\n%s", want, unit)
		}
	}
}

func TestAgentUnitIncludesLocalServiceSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("systemd units are Linux-specific")
	}
	unit := servicemgr.SystemdUnit(spec("agent", "/srv/shared", "/srv/plugins", "/var/lib/commandcenter-agent", "https://coordinator.example"))
	for _, want := range []string{`"-root" "/srv/shared"`, `"-plugins" "/srv/plugins"`, `"-url" "https://coordinator.example"`} {
		if !strings.Contains(unit, want) {
			t.Fatalf("agent unit missing %q:\n%s", want, unit)
		}
	}
}

func TestWindowsAgentServiceSpec(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows service command is platform-specific")
	}
	s := spec("agent", `D:\Shared`, `D:\Plugins`, `C:\ProgramData\CommandCenter\agent`, "https://coordinator.example")
	current, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{current, "agent", "-state", `C:\ProgramData\CommandCenter\agent`, "-root", `D:\Shared`, "-plugins", `D:\Plugins`, "-url", "https://coordinator.example"}
	if strings.Join(s.Command, "|") != strings.Join(want, "|") {
		t.Fatalf("Windows service command = %#v; want %#v", s.Command, want)
	}
}
