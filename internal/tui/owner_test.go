package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"
	"commandcenter/internal/api"
	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/device"
)

func TestOwnerClientReadsAgentDataAndTogglesGrant(t *testing.T) {
	grantCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/commands":
			var input api.Submit
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode submit: %v", err)
				return
			}
			if input.Text == "device list" {
				_ = json.NewEncoder(w).Encode(api.Reply{Devices: []device.Device{{ID: "agent-1", Status: device.ONLINE}}})
				return
			}
			if input.Text != "system status --device agent-1" {
				t.Errorf("submitted text = %q", input.Text)
			}
			cmd := command.Command{ID: "cmd-1", TargetDevice: "agent-1", Status: command.QUEUED}
			_ = json.NewEncoder(w).Encode(api.Reply{Command: &cmd})
		case "GET /v1/admin/peers":
			_ = json.NewEncoder(w).Encode([]coordinator.Peer{{ID: "agent-1", State: coordinator.Approved}})
		case "GET /v1/admin/capabilities":
			if r.URL.Query().Get("device") != "agent-1" {
				t.Errorf("capability device query = %q", r.URL.Query().Get("device"))
			}
			_ = json.NewEncoder(w).Encode([]coordinator.Declared{{Manifest: capability.Manifest{Name: "system.status"}, Granted: true}})
		case "GET /v1/admin/history":
			_ = json.NewEncoder(w).Encode([]command.Command{{ID: "cmd-1", TargetDevice: "agent-1", Status: command.SUCCEEDED}})
		case "POST /v1/admin/grant", "POST /v1/admin/ungrant":
			grantCalls++
			_ = json.NewEncoder(w).Encode(api.Reply{})
		case "GET /v1/commands/cmd-1":
			cmd := command.Command{ID: "cmd-1", TargetDevice: "agent-1", Status: command.SUCCEEDED}
			_ = json.NewEncoder(w).Encode(api.Reply{Command: &cmd})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	owner := &ownerClient{http: server.Client(), base: server.URL + "/v1"}
	ctx := context.Background()
	devices, err := owner.devices(ctx)
	if err != nil || len(devices) != 1 || devices[0].ID != "agent-1" {
		t.Fatalf("devices = %#v, %v", devices, err)
	}
	peers, err := owner.peers(ctx)
	if err != nil || len(peers) != 1 || peers[0].State != coordinator.Approved {
		t.Fatalf("peers = %#v, %v", peers, err)
	}
	caps, err := owner.capabilities(ctx, "agent-1")
	if err != nil || len(caps) != 1 || !caps[0].Granted {
		t.Fatalf("capabilities = %#v, %v", caps, err)
	}
	history, err := owner.history(ctx)
	if err != nil || len(history) != 1 {
		t.Fatalf("history = %#v, %v", history, err)
	}
	reply, err := owner.submit(ctx, "system status --device agent-1")
	if err != nil || reply.Command == nil || reply.Command.ID != "cmd-1" {
		t.Fatalf("submit = %#v, %v", reply, err)
	}
	status, err := owner.command(ctx, "cmd-1")
	if err != nil || status.Command == nil || status.Command.Status != command.SUCCEEDED {
		t.Fatalf("status = %#v, %v", status, err)
	}
	if err := owner.toggleGrant(ctx, "agent-1", "system.status", false); err != nil || grantCalls != 1 {
		t.Fatalf("toggle grant err=%v calls=%d", err, grantCalls)
	}
}

func TestAgentCommandFormAddsSelectedTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/commands" {
			http.NotFound(w, r)
			return
		}
		var input api.Submit
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("decode submit: %v", err)
			return
		}
		if input.Text != "system status --device selected-agent" {
			t.Errorf("submitted command = %q", input.Text)
		}
		cmd := command.Command{ID: "cmd-1", TargetDevice: "selected-agent", Status: command.QUEUED}
		_ = json.NewEncoder(w).Encode(api.Reply{Command: &cmd})
	}))
	defer server.Close()
	owner := &ownerClient{http: server.Client(), base: server.URL + "/v1"}
	m := model{page: "command", owner: owner, selected: "selected-agent", commandText: "system status"}
	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	m = next.(model)
	if m.page != "command-result" || !m.busy || cmd == nil {
		t.Fatalf("after submit: page=%s busy=%v cmd=%v", m.page, m.busy, cmd != nil)
	}
	next = m
	msg := cmd()
	next, follow := next.Update(msg)
	m = next.(model)
	if m.currentCommand == nil || m.currentCommand.TargetDevice != "selected-agent" || follow == nil {
		t.Fatalf("command state %#v, poll=%v", m.currentCommand, follow != nil)
	}
}

func TestPendingApprovalRequiresMatchingFingerprintFromAgent(t *testing.T) {
	var approved api.Action
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/approve" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&approved); err != nil {
			t.Errorf("decode approval: %v", err)
		}
		_ = json.NewEncoder(w).Encode(api.Reply{})
	}))
	defer server.Close()
	m := model{
		page:  "pending",
		owner: &ownerClient{http: server.Client(), base: server.URL + "/v1"},
		peers: []coordinator.Peer{{ID: "agent-a", State: coordinator.Pending, KeyFingerprint: "abcdef1234567890"}},
	}
	next, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	m = next.(model)
	if !m.confirmApproval || m.approvalKey != "" {
		t.Fatalf("approval confirmation state = %#v", m)
	}
	for _, ch := range "abcdef123456" {
		next, _ = m.Update(tea.KeyPressMsg(tea.Key{Text: string(ch)}))
		m = next.(model)
	}
	if m.approvalKey != "abcdef123456" {
		t.Fatalf("typed fingerprint = %q", m.approvalKey)
	}
	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyReturn}))
	m = next.(model)
	if !m.busy || cmd == nil {
		t.Fatal("matching fingerprint did not start approval")
	}
	next, _ = m.Update(cmd())
	m = next.(model)
	if approved.DeviceID != "agent-a" || approved.Value != "abcdef123456" || m.peers[0].State != coordinator.Approved {
		t.Fatalf("approval action=%#v model=%#v", approved, m)
	}
}
