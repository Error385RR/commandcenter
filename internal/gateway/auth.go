package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type Permission string

const (
	DeviceRead        Permission = "device.read"
	CommandSubmit     Permission = "command.submit"
	CommandRead       Permission = "command.read"
	HistoryRead       Permission = "history.read"
	CapabilityRead    Permission = "capability.read"
	EnrollmentRead    Permission = "enrollment.read"
	EnrollmentApprove Permission = "enrollment.approve"
	DeviceRevoke      Permission = "device.revoke"
	CapabilityGrant   Permission = "capability.grant"
	CommandCancel     Permission = "command.cancel"
	PrincipalManage   Permission = "principal.manage"
	PairingCreate     Permission = "pairing.create"
	BackupCreate      Permission = "backup.create"
	AuditRead         Permission = "audit.read"
)

var allPermissions = []Permission{
	DeviceRead, CommandSubmit, CommandRead, HistoryRead, CapabilityRead, EnrollmentRead,
	EnrollmentApprove, DeviceRevoke, CapabilityGrant, CommandCancel,
	PrincipalManage, PairingCreate, BackupCreate, AuditRead,
}

var viewerPermissions = []Permission{DeviceRead, CommandRead, HistoryRead, CapabilityRead}
var operatorPermissions = []Permission{DeviceRead, CommandSubmit, CommandRead, HistoryRead, CapabilityRead, CommandCancel}

var principalIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

const SessionLifetime = 12 * time.Hour
const maxAuditEntries = 10000

func appendAudit(state *authState, entry AuditEntry) {
	state.Audit = append(state.Audit, entry)
	if len(state.Audit) > maxAuditEntries {
		state.Audit = slices.Clone(state.Audit[len(state.Audit)-maxAuditEntries:])
	}
}

type Principal struct {
	ID          string       `json:"id"`
	Permissions []Permission `json:"permissions"`
}

type Session struct {
	Token     string    `json:"token"`
	CSRFToken string    `json:"csrf_token"`
	Principal Principal `json:"principal"`
	ExpiresAt time.Time `json:"expires_at"`
}

type AuditEntry struct {
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Target  string    `json:"target,omitempty"`
	Outcome string    `json:"outcome"`
}

type storedPrincipal struct {
	ID          string       `json:"id"`
	Salt        string       `json:"salt"`
	Verifier    string       `json:"verifier"`
	Permissions []Permission `json:"permissions"`
}

type authState struct {
	Version    int                        `json:"version"`
	Principals map[string]storedPrincipal `json:"principals"`
	Audit      []AuditEntry               `json:"audit"`
}

type StateStore interface {
	Load() (authState, error)
	Save(authState) error
}

type FileStore struct{ Path string }

func (s FileStore) checkPlatform() error {
	if runtime.GOOS == "windows" {
		return errors.New("gateway credential storage currently requires Unix file permissions")
	}
	return nil
}

func (s FileStore) Load() (authState, error) {
	if err := s.checkPlatform(); err != nil {
		return authState{}, err
	}
	dirInfo, err := os.Lstat(filepath.Dir(s.Path))
	if errors.Is(err, os.ErrNotExist) {
		return authState{Version: 1, Principals: map[string]storedPrincipal{}}, nil
	}
	if err != nil {
		return authState{}, err
	}
	if !dirInfo.IsDir() || dirInfo.Mode().Perm()&0o077 != 0 {
		return authState{}, errors.New("gateway auth directory permissions must be 0700")
	}
	info, err := os.Lstat(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return authState{Version: 1, Principals: map[string]storedPrincipal{}}, nil
	}
	if err != nil {
		return authState{}, err
	}
	if !info.Mode().IsRegular() {
		return authState{}, errors.New("gateway auth path must be a regular file")
	}
	if info.Mode().Perm() != 0o600 {
		return authState{}, errors.New("gateway auth file permissions must be 0600")
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return authState{}, err
	}
	var state authState
	if err := json.Unmarshal(data, &state); err != nil {
		return authState{}, fmt.Errorf("read gateway auth state: %w", err)
	}
	if state.Version != 1 || state.Principals == nil {
		return authState{}, errors.New("unsupported or invalid gateway auth state")
	}
	return state, nil
}

func (s FileStore) Save(state authState) error {
	if err := s.checkPlatform(); err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !dirInfo.IsDir() {
		return errors.New("gateway auth directory must be a real directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gateway-auth-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.Path)
}

type Auth struct {
	mu       sync.Mutex
	store    StateStore
	state    authState
	sessions map[string]Session
	now      func() time.Time
}

func NewAuth(store StateStore) (*Auth, error) {
	state, err := store.Load()
	if err != nil {
		return nil, err
	}
	if state.Version != 1 {
		return nil, errors.New("unsupported or invalid gateway auth state")
	}
	if state.Principals == nil {
		state.Principals = map[string]storedPrincipal{}
	}
	return &Auth{store: store, state: state, sessions: map[string]Session{}, now: time.Now}, nil
}

func randomSecret() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func verifier(token string, salt []byte) []byte {
	value := make([]byte, 0, len(salt)+len(token))
	value = append(value, salt...)
	value = append(value, token...)
	sum := sha256.Sum256(value)
	return sum[:]
}

func (a *Auth) saveLocked() error { return a.store.Save(a.state) }

func cloneSession(session Session) Session {
	session.Principal.Permissions = slices.Clone(session.Principal.Permissions)
	return session
}

func (a *Auth) HasPrincipals() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.state.Principals) > 0
}

func (a *Auth) BootstrapAdmin() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.state.Principals) != 0 {
		return "", errors.New("gateway administrator is already bootstrapped")
	}
	token, err := randomSecret()
	if err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	previous := a.state
	a.state = cloneState(previous)
	a.state.Principals["admin"] = storedPrincipal{
		ID: "admin", Salt: base64.RawStdEncoding.EncodeToString(salt),
		Verifier:    base64.RawStdEncoding.EncodeToString(verifier(token, salt)),
		Permissions: slices.Clone(allPermissions),
	}
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: "local-bootstrap", Action: "principal.bootstrap", Target: "admin", Outcome: "succeeded"})
	if err := a.saveLocked(); err != nil {
		a.state = previous
		return "", err
	}
	return token, nil
}

func PermissionsForRole(role string) ([]Permission, error) {
	switch role {
	case "viewer":
		return slices.Clone(viewerPermissions), nil
	case "operator":
		return slices.Clone(operatorPermissions), nil
	case "administrator":
		return slices.Clone(allPermissions), nil
	default:
		return nil, errors.New("role must be viewer, operator, or administrator")
	}
}

func cloneState(state authState) authState {
	copy := authState{Version: state.Version, Principals: make(map[string]storedPrincipal, len(state.Principals)), Audit: slices.Clone(state.Audit)}
	for id, principal := range state.Principals {
		principal.Permissions = slices.Clone(principal.Permissions)
		copy.Principals[id] = principal
	}
	return copy
}

func (a *Auth) CreatePrincipal(sessionToken, id string, permissions []Permission) (string, error) {
	actor, err := a.Require(sessionToken, PrincipalManage)
	if err != nil {
		return "", err
	}
	if !principalIDPattern.MatchString(id) {
		return "", errors.New("principal ID must be 1-64 letters, digits, '.', '_' or '-'")
	}
	if len(permissions) == 0 {
		return "", errors.New("at least one permission is required")
	}
	for _, permission := range permissions {
		if !slices.Contains(allPermissions, permission) {
			return "", errors.New("unknown permission: " + string(permission))
		}
	}
	permissions = slices.Compact(slices.Sorted(slices.Values(permissions)))
	token, err := randomSecret()
	if err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.state.Principals[id]; exists {
		return "", errors.New("principal already exists")
	}
	previous := a.state
	a.state = cloneState(previous)
	a.state.Principals[id] = storedPrincipal{
		ID: id, Salt: base64.RawStdEncoding.EncodeToString(salt),
		Verifier:    base64.RawStdEncoding.EncodeToString(verifier(token, salt)),
		Permissions: slices.Clone(permissions),
	}
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: actor.Principal.ID, Action: "principal.create", Target: id, Outcome: "succeeded"})
	if err := a.saveLocked(); err != nil {
		a.state = previous
		return "", err
	}
	return token, nil
}

func (a *Auth) RevokePrincipal(sessionToken, id string, confirmed bool) error {
	actor, err := a.Require(sessionToken, PrincipalManage)
	if err != nil {
		return err
	}
	if !confirmed {
		if err := a.Audit(actor.Principal.ID, "principal.revoke", id, "confirmation_required"); err != nil {
			return err
		}
		return errors.New("explicit confirmation is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	target, exists := a.state.Principals[id]
	if !exists {
		return errors.New("principal not found")
	}
	if slices.Contains(target.Permissions, PrincipalManage) {
		managers := 0
		for _, principal := range a.state.Principals {
			if slices.Contains(principal.Permissions, PrincipalManage) {
				managers++
			}
		}
		if managers <= 1 {
			return errors.New("cannot revoke the last administrator")
		}
	}
	previous := a.state
	a.state = cloneState(previous)
	delete(a.state.Principals, id)
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: actor.Principal.ID, Action: "principal.revoke", Target: id, Outcome: "succeeded"})
	if err := a.saveLocked(); err != nil {
		a.state = previous
		return err
	}
	for token, session := range a.sessions {
		if session.Principal.ID == id {
			delete(a.sessions, token)
		}
	}
	return nil
}

func (a *Auth) Principals(sessionToken string) ([]Principal, error) {
	if _, err := a.Require(sessionToken, PrincipalManage); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Principal, 0, len(a.state.Principals))
	for _, stored := range a.state.Principals {
		out = append(out, Principal{ID: stored.ID, Permissions: slices.Clone(stored.Permissions)})
	}
	slices.SortFunc(out, func(a, b Principal) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (a *Auth) Login(credential string) (Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var matched *storedPrincipal
	for _, principal := range a.state.Principals {
		salt, err1 := base64.RawStdEncoding.DecodeString(principal.Salt)
		want, err2 := base64.RawStdEncoding.DecodeString(principal.Verifier)
		if err1 == nil && err2 == nil && subtle.ConstantTimeCompare(verifier(credential, salt), want) == 1 {
			p := principal
			matched = &p
			break
		}
	}
	if matched == nil {
		appendAudit(&a.state, AuditEntry{At: a.now(), Actor: "unknown", Action: "session.login", Outcome: "failed"})
		if err := a.saveLocked(); err != nil {
			return Session{}, err
		}
		return Session{}, errors.New("invalid credentials")
	}
	token, err := randomSecret()
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomSecret()
	if err != nil {
		return Session{}, err
	}
	session := Session{
		Token: token, CSRFToken: csrf,
		Principal: Principal{ID: matched.ID, Permissions: slices.Clone(matched.Permissions)},
		ExpiresAt: a.now().Add(SessionLifetime),
	}
	a.sessions[token] = cloneSession(session)
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: matched.ID, Action: "session.login", Outcome: "succeeded"})
	if err := a.saveLocked(); err != nil {
		delete(a.sessions, token)
		return Session{}, err
	}
	return cloneSession(session), nil
}

func (a *Auth) Session(token string) (Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[token]
	if !ok || !a.now().Before(session.ExpiresAt) {
		delete(a.sessions, token)
		return Session{}, errors.New("session is invalid or expired")
	}
	return cloneSession(session), nil
}

func (a *Auth) Require(token string, permission Permission) (Session, error) {
	session, err := a.Session(token)
	if err != nil {
		return Session{}, err
	}
	if !slices.Contains(session.Principal.Permissions, permission) {
		return Session{}, errors.New("permission denied")
	}
	return session, nil
}

func (a *Auth) Logout(token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[token]
	if !ok {
		return nil
	}
	delete(a.sessions, token)
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: session.Principal.ID, Action: "session.logout", Outcome: "succeeded"})
	return a.saveLocked()
}

func (a *Auth) Audit(actor, action, target, outcome string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	appendAudit(&a.state, AuditEntry{At: a.now(), Actor: actor, Action: action, Target: target, Outcome: outcome})
	return a.saveLocked()
}

func (a *Auth) AuditEntries(token string) ([]AuditEntry, error) {
	if _, err := a.Require(token, AuditRead); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.state.Audit), nil
}
