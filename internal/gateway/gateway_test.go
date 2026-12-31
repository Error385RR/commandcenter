package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"commandcenter/internal/api"
	"commandcenter/internal/device"
)

type memoryStore struct{ state authState }

func (s *memoryStore) Load() (authState, error) {
	if s.state.Principals == nil {
		return authState{Version: 1, Principals: map[string]storedPrincipal{}}, nil
	}
	return cloneState(s.state), nil
}
func (s *memoryStore) Save(state authState) error { s.state = cloneState(state); return nil }

type fakeOwner struct {
	calls []string
}

func (o *fakeOwner) Request(_ context.Context, method, route string, input, output any) error {
	o.calls = append(o.calls, method+" "+route)
	if route == "/commands" && method == http.MethodPost {
		if submit, ok := input.(api.Submit); ok && submit.Text == "device list" {
			data, _ := json.Marshal(struct{ Devices []device.Device }{Devices: []device.Device{{ID: "laptop"}}})
			return json.Unmarshal(data, output)
		}
	}
	return nil
}

func newTestApp(t *testing.T) (*Application, string, *fakeOwner) {
	t.Helper()
	store := &memoryStore{}
	auth, err := NewAuth(store)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := auth.BootstrapAdmin()
	if err != nil {
		t.Fatal(err)
	}
	session, err := auth.Login(credential)
	if err != nil {
		t.Fatal(err)
	}
	owner := &fakeOwner{}
	return newApplication(auth, owner), session.Token, owner
}

func TestBootstrapStoresOnlyVerifierAndCreatesSessions(t *testing.T) {
	store := &memoryStore{}
	auth, err := NewAuth(store)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := auth.BootstrapAdmin()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(store.state)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), credential) {
		t.Fatal("credential was saved in plaintext")
	}
	if _, err := auth.BootstrapAdmin(); err == nil {
		t.Fatal("second bootstrap should be refused")
	}
	if _, err := auth.Login("wrong"); err == nil {
		t.Fatal("invalid credential accepted")
	}
	session, err := auth.Login(credential)
	if err != nil || session.CSRFToken == "" || !session.ExpiresAt.After(time.Now()) {
		t.Fatalf("Login() = %#v, %v", session, err)
	}
	if _, err := auth.Require(session.Token, DeviceRevoke); err != nil {
		t.Fatalf("administrator permission missing: %v", err)
	}
	if err := auth.RevokePrincipal(session.Token, "admin", true); err == nil {
		t.Fatal("last administrator was revoked")
	}
	app := newApplication(auth, &fakeOwner{})
	if err := app.ValidateCSRF(session.Token, session.CSRFToken); err != nil {
		t.Fatalf("valid CSRF token rejected: %v", err)
	}
	if err := app.ValidateCSRF(session.Token, "incorrect"); err == nil {
		t.Fatal("invalid CSRF token accepted")
	}
	if err := auth.Logout(session.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Session(session.Token); err == nil {
		t.Fatal("logged-out session remained valid")
	}
}

func TestFileStoreKeepsCredentialPrivateAndSessionsEphemeral(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("gateway file permissions are Unix-only in this milestone")
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	auth, err := NewAuth(FileStore{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := auth.BootstrapAdmin()
	if err != nil {
		t.Fatal(err)
	}
	session, err := auth.Login(credential)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), credential) {
		t.Fatal("credential was saved in plaintext")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("auth file mode = %v", info.Mode().Perm())
	}
	reloaded, err := NewAuth(FileStore{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.Session(session.Token); err == nil {
		t.Fatal("session survived a process restart")
	}
}

func TestFileStoreRejectsBroadPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("gateway file permissions are Unix-only in this milestone")
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"principals":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAuth(FileStore{Path: path}); err == nil {
		t.Fatal("world-readable auth file was accepted")
	}
}

func TestApplicationEnforcesPermissionsAndConfirmation(t *testing.T) {
	app, adminSession, owner := newTestApp(t)
	devices, err := app.ListDevices(context.Background(), adminSession)
	if err != nil || len(devices) != 1 || devices[0].ID != "laptop" {
		t.Fatalf("ListDevices() = %#v, %v", devices, err)
	}
	viewerCredential, err := app.CreatePrincipal(adminSession, "viewer1", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := app.Login(viewerCredential)
	if err != nil {
		t.Fatal(err)
	}
	viewer.Principal.Permissions = append(viewer.Principal.Permissions, CommandSubmit)
	before := len(owner.calls)
	if _, err := app.ListPeers(context.Background(), viewer.Token); err == nil {
		t.Fatal("viewer inspected enrollment peers")
	}
	if _, err := app.AuditEntries(viewer.Token); err == nil {
		t.Fatal("viewer inspected gateway audit records")
	}
	if _, err := app.SubmitCommand(context.Background(), viewer.Token, "system status --device laptop"); err == nil {
		t.Fatal("viewer submitted a command")
	}
	if len(owner.calls) != before {
		t.Fatal("unauthorized operation reached the Owner API")
	}
	if err := app.RevokeDevice(context.Background(), adminSession, "laptop", false); err == nil {
		t.Fatal("sensitive action without confirmation succeeded")
	}
	if len(owner.calls) != before {
		t.Fatal("unconfirmed action reached the Owner API")
	}
	if _, err := app.SubmitCommand(context.Background(), adminSession, "system status --device laptop"); err != nil {
		t.Fatal(err)
	}
	if err := app.RevokeDevice(context.Background(), adminSession, "laptop", true); err != nil {
		t.Fatal(err)
	}
	if len(owner.calls) != before+2 || owner.calls[len(owner.calls)-1] != "POST /admin/revoke" {
		t.Fatalf("unexpected owner calls: %v", owner.calls)
	}
	entries, err := app.auth.AuditEntries(adminSession)
	if err != nil {
		t.Fatal(err)
	}
	foundRequested, foundSucceeded := false, false
	for _, entry := range entries {
		if entry.Action == "peer.revoke" && entry.Target == "laptop" {
			foundRequested = foundRequested || entry.Outcome == "requested"
			foundSucceeded = foundSucceeded || entry.Outcome == "succeeded"
		}
	}
	if !foundRequested || !foundSucceeded {
		t.Fatalf("mutation audit records missing: %#v", entries)
	}
}
