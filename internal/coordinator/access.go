package coordinator

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"commandcenter/internal/capability"
	"commandcenter/internal/device"
)

type PeerState string

const (
	Pending  PeerState = "PENDING"
	Approved PeerState = "APPROVED"
	Revoked  PeerState = "REVOKED"
	Expired  PeerState = "EXPIRED"
)

// Peer is the owner's trust decision about a device.
type Peer struct {
	ID              string
	State           PeerState
	CSR             []byte
	Certificate     []byte
	KeyFingerprint  string
	CertFingerprint string
	PendingUntil    time.Time `json:",omitempty"`
	Grants          []string
	GrantHashes     map[string]string // definition approved for each grant
}

var deviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

const maxPendingEnrollments = 100
const pendingEnrollmentTTL = 10 * time.Minute

// AllowEnrollmentRequests opens a short in-memory window for requests without
// a one-time pairing token.
func (c *Coordinator) AllowEnrollmentRequests(duration time.Duration) error {
	if duration <= 0 || duration > 15*time.Minute {
		return errors.New("request window must be greater than zero and at most 15m")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enrollmentRequestsUntil = time.Now().Add(duration)
	return nil
}

func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (c *Coordinator) putPeer(p Peer) error {
	if err := c.save(map[[2]string]any{{"peer", p.ID}: p}); err != nil {
		return err
	}
	c.peers[p.ID] = p
	return nil
}

// NewToken returns a single-use pairing token. It is held in memory only, so a
// restart cancels outstanding tokens.
func (c *Coordinator) NewToken(ttl time.Duration) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokens[hashHex([]byte(token))] = time.Now().Add(ttl)
	return token, nil
}

// Enroll records a pending request. It grants no access.
func (c *Coordinator) Enroll(token, id string, csr []byte) error {
	if !deviceID.MatchString(id) {
		return errors.New("device ID must be 1-64 letters, digits, '-' or '_'")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := hashHex([]byte(token))
	expires, ok := c.tokens[key]
	if !ok || !time.Now().Before(expires) {
		return errors.New("invalid or expired pairing token")
	}
	delete(c.tokens, key)
	if err := c.expirePendingLocked(time.Now()); err != nil {
		return err
	}
	return c.putPendingEnrollment(id, csr, true)
}

// RequestEnrollment creates a pending request without a pairing token. The
// owner must have opened a short request window, the caller must still pin the
// coordinator CA, and this grants no access until the owner approves the key.
func (c *Coordinator) RequestEnrollment(id string, csr []byte) error {
	if !deviceID.MatchString(id) {
		return errors.New("device ID must be 1-64 letters, digits, '-' or '_'")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.expirePendingLocked(time.Now()); err != nil {
		return err
	}
	if !time.Now().Before(c.enrollmentRequestsUntil) {
		return errors.New("automatic enrollment requests are closed; ask the owner to run admin allow-requests 5m")
	}
	if old, ok := c.peers[id]; ok && old.State == Revoked {
		return errors.New("device was revoked; a new pairing token is required")
	}
	return c.putPendingEnrollment(id, csr, false)
}

// putPendingEnrollment requires c.mu to be held.
func (c *Coordinator) putPendingEnrollment(id string, csr []byte, tokenAuthorized bool) error {
	if len(csr) == 0 || len(csr) > 16<<10 {
		return errors.New("certificate request is empty or too large")
	}
	request, err := x509.ParseCertificateRequest(csr)
	if err != nil || request.CheckSignature() != nil {
		return errors.New("invalid certificate request")
	}
	if old, ok := c.peers[id]; ok && old.State == Approved {
		return errors.New("device is already approved; revoke it first")
	}
	if old, ok := c.peers[id]; ok && old.State == Pending {
		if old.KeyFingerprint == hashHex(csr) {
			return nil
		}
		return errors.New("a different request is already pending for this device")
	}
	if old, ok := c.peers[id]; ok && old.State == Revoked && !tokenAuthorized {
		return errors.New("device was revoked; a new pairing token is required")
	}
	pending := 0
	for _, peer := range c.peers {
		if peer.State == Pending {
			pending++
		}
	}
	if pending >= maxPendingEnrollments {
		return errors.New("too many pending enrollment requests; ask the owner to clear pending requests")
	}
	return c.putPeer(Peer{ID: id, State: Pending, CSR: csr, KeyFingerprint: hashHex(csr), PendingUntil: time.Now().Add(pendingEnrollmentTTL)})
}

// RejectEnrollment removes an unapproved request while keeping its ID revoked.
func (c *Coordinator) RejectEnrollment(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.expirePendingLocked(time.Now()); err != nil {
		return err
	}
	p, ok := c.peers[id]
	if !ok || p.State != Pending {
		return errors.New("no pending request for this device")
	}
	p.State, p.CSR, p.PendingUntil = Revoked, nil, time.Time{}
	return c.putPeer(p)
}

func (c *Coordinator) expirePendingLocked(now time.Time) error {
	for _, p := range c.peers {
		if p.State == Pending && (p.PendingUntil.IsZero() || !now.Before(p.PendingUntil)) {
			p.State, p.CSR, p.PendingUntil = Expired, nil, time.Time{}
			if err := c.putPeer(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// Approve issues a certificate if keyPrefix matches the request the owner saw.
func (c *Coordinator) Approve(id, keyPrefix string, sign func(string, []byte) ([]byte, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.expirePendingLocked(time.Now()); err != nil {
		return err
	}
	p, ok := c.peers[id]
	if !ok || p.State != Pending {
		return errors.New("no pending request for this device")
	}
	if len(keyPrefix) < 8 || !strings.HasPrefix(p.KeyFingerprint, keyPrefix) {
		return errors.New("key fingerprint does not match (give at least 8 characters)")
	}
	cert, err := sign(id, p.CSR)
	if err != nil {
		return err
	}
	p.State, p.Certificate, p.CertFingerprint, p.PendingUntil = Approved, cert, hashHex(cert), time.Time{}
	return c.putPeer(p)
}

// Revoke removes trust and all grants immediately.
func (c *Coordinator) Revoke(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.peers[id]
	if !ok {
		return errors.New("unknown device")
	}
	p.State, p.Grants, p.GrantHashes, p.CSR, p.PendingUntil = Revoked, nil, nil, nil, time.Time{}
	if err := c.putPeer(p); err != nil {
		return err
	}
	if d, ok := c.devices[id]; ok {
		d.Status = device.OFFLINE
		c.devices[id] = d
	}
	return c.abandon(id)
}

func (c *Coordinator) SetGrant(id, name string, allowed bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.peers[id]
	if !ok || p.State != Approved {
		return errors.New("device is not approved")
	}
	_, registered := c.capabilityDefinitions[name]
	_, declared := c.manifests[id][name]
	if allowed && !registered && !declared {
		return errors.New("device has not declared this capability")
	}
	grants := slices.DeleteFunc(slices.Clone(p.Grants), func(g string) bool { return g == name })
	hashes := maps.Clone(p.GrantHashes)
	if hashes == nil {
		hashes = map[string]string{}
	}
	delete(hashes, name)
	if allowed {
		grants = append(grants, name)
		hashes[name] = c.definitionHash(id, name)
	}
	p.GrantHashes = hashes
	p.Grants = grants
	return c.putPeer(p)
}

func (c *Coordinator) Peers() []Peer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Peer, 0, len(c.peers))
	for _, p := range c.peers {
		if p.State == Pending && (p.PendingUntil.IsZero() || !time.Now().Before(p.PendingUntil)) {
			continue
		}
		p.Grants = slices.Clone(p.Grants)
		out = append(out, p)
	}
	return out
}

func (c *Coordinator) Peer(id string) (Peer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.peers[id]
	if ok && p.State == "" {
		return Peer{}, false
	}
	if ok && p.State == Pending && (p.PendingUntil.IsZero() || !time.Now().Before(p.PendingUntil)) {
		p.State, p.CSR, p.PendingUntil = Expired, nil, time.Time{}
		if err := c.putPeer(p); err != nil {
			return Peer{}, false
		}
	}
	return p, ok
}

// Trusted reports whether cert is the current certificate of an approved device.
func (c *Coordinator) Trusted(id string, cert []byte) bool {
	p, ok := c.Peer(id)
	return ok && p.State == Approved && p.CertFingerprint == hashHex(cert)
}

// permitted fails closed when grants are required. A grant applies only to the
// definition the owner saw.
func (c *Coordinator) permitted(id, name string) bool {
	if !c.RequireGrants {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.peers[id]
	return ok && p.State == Approved && slices.Contains(p.Grants, name) &&
		p.GrantHashes[name] == c.definitionHash(id, name)
}

// definitionHash requires c.mu to be held.
func (c *Coordinator) definitionHash(id, name string) string {
	if m, ok := c.manifests[id][name]; ok {
		return m.Hash()
	}
	return ""
}

// Declared is one capability of a device and whether it may run now.
type Declared struct {
	capability.Manifest
	Granted bool
}

func (c *Coordinator) Capabilities(id string) []Declared {
	c.mu.RLock()
	list := slices.Collect(maps.Values(c.manifests[id]))
	c.mu.RUnlock()
	slices.SortFunc(list, func(a, b capability.Manifest) int { return strings.Compare(a.Name, b.Name) })
	out := make([]Declared, len(list))
	for i, m := range list {
		out[i] = Declared{m, c.permitted(id, m.Name)}
	}
	return out
}
