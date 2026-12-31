package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestActionsMatchExistingCLI(t *testing.T) {
	checks := []struct {
		service string
		label   string
		args    []string
		form    string
	}{
		{"coordinator", "Status", []string{"status", "coordinator"}, ""},
		{"agent", "Restart", []string{"restart", "agent"}, ""},
		{"gateway", "Check gateway and Owner API", nil, "gateway-check"},
	}
	for _, check := range checks {
		t.Run(check.service+"/"+check.label, func(t *testing.T) {
			for _, got := range actionsFor(check.service) {
				if got.label == check.label {
					if strings.Join(got.args, " ") != strings.Join(check.args, " ") || got.form != check.form {
						t.Fatalf("args = %q, want %q", got.args, check.args)
					}
					return
				}
			}
			t.Fatalf("action %q not found", check.label)
		})
	}
}

func TestModelNavigationAndAgentSetupForm(t *testing.T) {
	m := model{}
	next, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	m = next.(model)
	if m.cursor != 1 {
		t.Fatalf("cursor after down = %d", m.cursor)
	}
	next, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	m = next.(model)
	if m.service != 1 || m.cursor != 0 {
		t.Fatalf("service/cursor after right = %d/%d", m.service, m.cursor)
	}
	next, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	m = next.(model)
	if m.form == nil || m.form.kind != "agent-auto-install" || m.busy {
		t.Fatalf("automatic enrollment form not opened: form=%#v busy=%v", m.form, m.busy)
	}
	if !strings.Contains(m.View().Content, "Trusted coordinator CA fingerprint") {
		t.Fatal("view does not show agent setup form")
	}
}

func TestFormArgsBuildExistingCommands(t *testing.T) {
	agent := newForm("agent-install")
	setField(agent, "join", "one-time-token")
	setField(agent, "id", "workstation-1")
	setField(agent, "url", "https://cc.example:27465")
	setField(agent, "root", `C:\Shared Files`)
	setField(agent, "plugins", `C:\CC Plugins`)
	args, err := formArgs(agent)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"install", "agent", "-join", "one-time-token", "-id", "workstation-1", "-url", "https://cc.example:27465", "-root", `C:\Shared Files`, "-plugins", `C:\CC Plugins`}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("agent args = %#v, want %#v", args, want)
	}
	gateway := newForm("gateway-run")
	args, err = formArgs(gateway)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"gateway", "run", "-state", "gateway-state", "-socket", gateway.fields[1].value, "-listen", "127.0.0.1:8787", "-origin", "http://localhost:8787"}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("gateway args = %#v, want %#v", args, want)
	}
}

func TestCommandOutputStaysVisibleUntilDismissed(t *testing.T) {
	m := model{busy: true}
	next, _ := m.Update(commandOutputMsg{output: "coordinator is active"})
	m = next.(model)
	if !m.showResult || m.busy || !strings.Contains(m.View().Content, "coordinator is active") {
		t.Fatalf("command result was not retained: %#v", m)
	}
	next, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	m = next.(model)
	if !m.showResult {
		t.Fatal("result dismissed by unrelated key")
	}
	next, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	m = next.(model)
	if m.showResult || m.result != "" {
		t.Fatalf("result page did not dismiss: %#v", m)
	}
}

func setField(form *inputForm, name, value string) {
	for i := range form.fields {
		if form.fields[i].name == name {
			form.fields[i].value = value
			return
		}
	}
}
