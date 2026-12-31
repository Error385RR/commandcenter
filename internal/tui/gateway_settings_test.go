package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestGatewaySettingsPersistAndValidate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commandcenter", "gateway.json")
	want := gatewaySettings{State: "/var/lib/commandcenter-gateway", Socket: "/run/commandcenter/owner.sock", Listen: "127.0.0.1:9090", Origin: "https://cc.example"}
	if err := validateGatewaySettings(want); err != nil {
		t.Fatal(err)
	}
	if err := saveGatewaySettings(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadGatewaySettings(path)
	if err != nil || got != want {
		t.Fatalf("loaded settings = %#v, %v; want %#v", got, err, want)
	}
	want.Listen = "127.0.0.1:9091"
	if err := saveGatewaySettings(path, want); err != nil {
		t.Fatalf("replace saved settings: %v", err)
	}
	got, err = loadGatewaySettings(path)
	if err != nil || got != want {
		t.Fatalf("updated settings = %#v, %v; want %#v", got, err, want)
	}
	bad := want
	bad.Origin = "https://cc.example/admin"
	if err := validateGatewaySettings(bad); err == nil {
		t.Fatal("origin with a path should be rejected")
	}
}

func TestGatewayMenuUsesSavedSettingsAndServiceActions(t *testing.T) {
	want := gatewaySettings{State: "/var/lib/commandcenter-gateway", Socket: "/run/commandcenter/owner.sock", Listen: "127.0.0.1:9090", Origin: "https://cc.example"}
	m := model{page: "gateway", gateway: want}
	choices := actionsFor("gateway")
	foundInstall := false
	for i, choice := range choices {
		if choice.label == "Install/reconfigure gateway service" {
			m.cursor = i
			foundInstall = true
			break
		}
	}
	if !foundInstall {
		t.Fatal("gateway service configuration action not found")
	}
	next, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	form := next.(model).form
	if form == nil || form.kind != "gateway-install" {
		t.Fatalf("opened form = %#v", form)
	}
	for _, field := range form.fields {
		var value string
		switch field.name {
		case "state":
			value = want.State
		case "socket":
			value = want.Socket
		case "listen":
			value = want.Listen
		case "origin":
			value = want.Origin
		}
		if field.value != value {
			t.Errorf("field %s = %q; want %q", field.name, field.value, value)
		}
	}
	if !strings.Contains(m.gatewayView().Content, "https://cc.example") {
		t.Fatal("gateway overview does not show saved settings")
	}
}

func TestAgentMenuHasLocalConfigurationForm(t *testing.T) {
	choices := actionsFor("agent")
	var configFound bool
	for _, choice := range choices {
		if choice.form == "agent-config" {
			configFound = true
		}
	}
	if !configFound {
		t.Fatal("local agent configuration action is missing")
	}
	form := newForm("agent-config")
	form.fields[0].value = "https://coordinator.example"
	form.fields[1].value = "/srv/shared"
	args, err := formArgs(form)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"install", "agent", "-url", "https://coordinator.example", "-root", "/srv/shared"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("agent config args = %#v; want %#v", args, want)
	}
}

func TestAgentAutomaticEnrollmentForm(t *testing.T) {
	choices := actionsFor("agent")
	if len(choices) == 0 || choices[0].form != "agent-auto-install" {
		t.Fatal("automatic enrollment should be the first agent setup action")
	}
	form := newForm("agent-auto-install")
	form.fields[0].value = "desktop"
	form.fields[1].value = "https://coordinator.example:27465"
	form.fields[2].value = strings.Repeat("a", 64)
	args, err := formArgs(form)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"install", "agent", "-auto-enroll", "-id", "desktop", "-ca", strings.Repeat("a", 64), "-url", "https://coordinator.example:27465"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("automatic enrollment args = %#v; want %#v", args, want)
	}
}

func TestJoinTokenPasteIsAcceptedAndRemainsMasked(t *testing.T) {
	m := model{form: newForm("agent-install")}
	secret := "very-long-join-token-value"
	next, _ := m.Update(tea.PasteMsg{Content: secret + "\r\n"})
	m = next.(model)
	if got := m.form.fields[0].value; got != secret {
		t.Fatalf("pasted join token = %q; want %q", got, secret)
	}
	if strings.Contains(m.formView().Content, secret) {
		t.Fatal("join token was rendered without masking")
	}
}
