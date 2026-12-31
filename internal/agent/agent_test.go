package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"commandcenter/internal/api"
	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/identity"
	"commandcenter/internal/protocol"
)

type env struct {
	c             *coordinator.Coordinator
	ca            *identity.CA
	admin, agents *httptest.Server
}

func setup(t *testing.T) env {
	t.Helper()
	ca, err := identity.LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := coordinator.NewCoordinator()
	c.RequireGrants = true
	e := env{c: c, ca: ca, admin: httptest.NewServer(api.Admin(c, ca, nil, nil))}
	e.agents = httptest.NewUnstartedServer(api.Agents(c))
	if e.agents.TLS, err = ca.ServerConfig(); err != nil {
		t.Fatal(err)
	}
	e.agents.StartTLS()
	t.Cleanup(func() { e.admin.Close(); e.agents.Close() })
	return e
}

// enroll runs the real pairing flow, approving as the owner would.
func (e env) enroll(t *testing.T, id string) *Agent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	token, _ := e.c.NewToken(time.Minute)
	dir := t.TempDir()
	err := Enroll(ctx, e.agents.URL, e.ca.Fingerprint(), token, id, dir, func(key string) {
		if err := e.c.Approve(id, key, e.ca.SignDevice); err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	a := New(e.agents.URL, id, "pc", filepath.Join(dir, "journal"))
	if a.Client, _, err = Credentials(e.agents.URL, e.ca.Fingerprint(), dir); err != nil {
		t.Fatal(err)
	}
	return a
}

func (e env) submit(t *testing.T, text string) api.Reply {
	t.Helper()
	body, _ := json.Marshal(api.Submit{Text: text})
	res, err := http.Post(e.admin.URL+"/v1/commands", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var reply api.Reply
	json.NewDecoder(res.Body).Decode(&reply)
	return reply
}

func TestPermissionsAndRevocation(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	ctx := context.Background()
	if err := a.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	// Approval alone grants nothing.
	if s := e.submit(t, "system status --device d1").Command.Status; s != command.REJECTED {
		t.Fatal(s)
	}
	if err := e.c.SetGrant("d1", "system.status", true); err != nil {
		t.Fatal(err)
	}
	id := e.submit(t, "system status --device d1").Command.ID
	if err := a.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.c.GetCommandStatus(id); s != command.SUCCEEDED {
		t.Fatal(s)
	}
	if err := e.c.Revoke("d1"); err != nil {
		t.Fatal(err)
	}
	if a.Hello(ctx) == nil {
		t.Fatal("revoked device still accepted")
	}
}

func TestUntrustedClientsRefused(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	anonymous := New(e.agents.URL, "d1", "pc", t.TempDir())
	anonymous.Client = client(identity.PinnedConfig(e.ca.Fingerprint(), identity.ServerName))
	if anonymous.Hello(ctx) == nil {
		t.Fatal("no certificate accepted")
	}
	anonymous.Client = client(identity.PinnedConfig(strings.Repeat("0", 64), identity.ServerName))
	if err := anonymous.Hello(ctx); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatal(err)
	}
	if e.c.Enroll("wrong", "d1", nil) == nil {
		t.Fatal("bad token accepted")
	}
}

func TestCommandNeverRunsTwice(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	ctx := context.Background()
	runs := 0
	a.Declare(Capability{a.Capabilities["system.status"].Manifest,
		func(context.Context, map[string]string) (string, error) { runs++; return "ok", nil }})
	a.Hello(ctx)
	// Grant after the manifest is known, so it applies to that definition.
	e.c.SetGrant("d1", "system.status", true)
	// The journal says it already started, as after a crash mid-command.
	id := e.submit(t, "system status --device d1").Command.ID
	if err := a.Journal.Save(id, Entry{StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := a.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.c.GetCommandStatus(id); runs != 0 || s != command.UNKNOWN {
		t.Fatal(runs, s)
	}
}

func TestSearchStaysInsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "shared")
	os.MkdirAll(root, 0o700)
	os.WriteFile(filepath.Join(root, "Notes.txt"), nil, 0o600)
	os.WriteFile(filepath.Join(base, "secret.txt"), nil, 0o600)
	os.Symlink(base, filepath.Join(root, "escape"))
	a := New("", "d1", "pc", t.TempDir())
	defer a.Close()
	if err := a.AllowFiles(root); err != nil {
		t.Fatal(err)
	}
	find := func(path string) (string, error) {
		return a.Capabilities["files.search"].Run(context.Background(), map[string]string{"path": path, "name": "txt"})
	}
	if out, err := find("."); err != nil || out != "Notes.txt" {
		t.Fatal(out, err)
	}
	for _, p := range []string{"..", "/etc", "escape"} {
		if out, _ := find(p); strings.Contains(out, "secret") || strings.Contains(out, "passwd") {
			t.Fatal(p, out)
		}
	}
}

func TestOwnerAPIGuard(t *testing.T) {
	e := setup(t)
	res, err := http.Post(e.admin.URL+"/v1/admin/token", "text/plain", strings.NewReader("x"))
	if err != nil || res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatal(res, err)
	}
	// The agent port must not expose any owner action.
	a := New(e.agents.URL, "x", "x", t.TempDir())
	a.Client = client(identity.PinnedConfig(e.ca.Fingerprint(), identity.ServerName))
	if code, _ := a.call(context.Background(), "POST", "/v1/admin/token", nil, nil); code != http.StatusNotFound {
		t.Fatal(code)
	}
}

func TestManifestDrivenCapability(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	ctx := context.Background()
	// A capability the coordinator has never heard of.
	echo := Capability{capability.Manifest{Name: "test.echo", Version: 1, Risk: capability.Read,
		Description: "Repeat text", Options: []capability.Option{{Name: "text", Required: true}}},
		func(_ context.Context, o map[string]string) (string, error) { return o["text"], nil }}
	a.Declare(echo)
	if err := a.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	run := func() command.CommandStatus {
		r := e.submit(t, "test echo --device d1 --text hi")
		if err := a.Step(ctx); err != nil {
			t.Fatal(err)
		}
		s, _ := e.c.GetCommandStatus(r.Command.ID)
		return s
	}
	if s := run(); s != command.REJECTED {
		t.Fatal("ran without a grant", s)
	}
	if err := e.c.SetGrant("d1", "test.echo", true); err != nil {
		t.Fatal(err)
	}
	if s := run(); s != command.SUCCEEDED {
		t.Fatal(s)
	}
	for _, bad := range []string{"test echo --device d1", "test echo --device d1 --text a --extra b"} {
		if s := e.submit(t, bad).Command.Status; s != command.REJECTED {
			t.Fatal(bad, s)
		}
	}
	// Changing the definition lapses the grant.
	echo.Version = 2
	a.Declare(echo)
	a.Hello(ctx)
	if s := run(); s != command.REJECTED {
		t.Fatal("grant survived a changed definition", s)
	}
	// Built-in names cannot be claimed by an agent.
	echo.Name = "device.list"
	a.Declare(echo)
	if a.Hello(ctx) == nil {
		t.Fatal("reserved name accepted")
	}
}

func TestInterruptedCommandIsReconciled(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	ctx := context.Background()
	a.Hello(ctx)
	e.c.SetGrant("d1", "system.status", true)
	id := e.submit(t, "system status --device d1").Command.ID
	e.c.HandleCommandResponse("d1", protocol.CommandResponse{CommandID: id, Accepted: true})
	e.c.MarkStale(-time.Second) // the link drops; negative timeout avoids zero-resolution clock flakiness
	if s, _ := e.c.GetCommandStatus(id); s != command.RECOVERY_REQUIRED {
		t.Fatal(s)
	}
	a.Hello(ctx)
	if err := a.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.c.GetCommandStatus(id); s != command.SUCCEEDED {
		t.Fatal(s)
	}
}

func TestEnrollPendingWaitsForCoordinatorApproval(t *testing.T) {
	e := setup(t)
	if err := e.c.AllowEnrollmentRequests(time.Minute); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	keyPrefix := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- EnrollPending(ctx, e.agents.URL, e.ca.Fingerprint(), "auto-agent", dir, func(key string) {
			keyPrefix <- key
		})
	}()
	var prefix string
	select {
	case prefix = <-keyPrefix:
	case err := <-done:
		t.Fatalf("enrollment ended before request appeared: %v", err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for pending request")
	}
	p, ok := e.c.Peer("auto-agent")
	if !ok || p.State != coordinator.Pending {
		t.Fatalf("peer = %#v, exists=%v; want pending", p, ok)
	}
	if err := e.c.Approve("auto-agent", prefix, e.ca.SignDevice); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("agent did not observe owner approval")
	}
	if _, _, err := Credentials(e.agents.URL, e.ca.Fingerprint(), dir); err != nil {
		t.Fatalf("approved agent credentials were not saved: %v", err)
	}
	if err := e.c.Revoke("auto-agent"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.RequestEnrollment("auto-agent", nil); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked device re-enrollment error = %v", err)
	}
}

func TestHeartbeatsDuringSlowCommand(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	ctx := context.Background()
	a.Heartbeat = 10 * time.Millisecond
	var during command.CommandStatus
	var id string
	a.Declare(Capability{a.Capabilities["system.status"].Manifest,
		func(context.Context, map[string]string) (string, error) {
			time.Sleep(300 * time.Millisecond)
			e.c.MarkStale(200 * time.Millisecond)
			during, _ = e.c.GetCommandStatus(id)
			return "ok", nil
		}})
	a.Hello(ctx)
	e.c.SetGrant("d1", "system.status", true)
	id = e.submit(t, "system status --device d1").Command.ID
	if err := a.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if during != command.ACCEPTED {
		t.Fatal("device looked offline while busy:", during)
	}
}

func TestRevokeClosesCommands(t *testing.T) {
	e := setup(t)
	a := e.enroll(t, "d1")
	a.Hello(context.Background())
	e.c.SetGrant("d1", "system.status", true)
	id := e.submit(t, "system status --device d1").Command.ID
	if err := e.c.Revoke("d1"); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.c.GetCommandStatus(id); s != command.FAILED {
		t.Fatal(s)
	}
}
