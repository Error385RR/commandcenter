package coordinator

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"strings"
	"testing"
	"time"
)

func enrollmentCSR(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return csr
}

func TestApprovalOnlyEnrollmentWindowExpiryAndRevocation(t *testing.T) {
	c := NewCoordinator()
	csr := enrollmentCSR(t)
	if err := c.RequestEnrollment("agent-one", csr); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("request outside owner window = %v", err)
	}
	if err := c.AllowEnrollmentRequests(time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := c.RequestEnrollment("agent-one", []byte("not a CSR")); err == nil || !strings.Contains(err.Error(), "certificate request") {
		t.Fatalf("invalid CSR error = %v", err)
	}
	if err := c.RequestEnrollment("agent-one", csr); err != nil {
		t.Fatal(err)
	}
	if err := c.RejectEnrollment("agent-one"); err != nil {
		t.Fatal(err)
	}
	if err := c.RequestEnrollment("agent-one", csr); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("request for rejected ID = %v", err)
	}
	token, err := c.NewToken(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Enroll(token, "agent-one", csr); err != nil {
		t.Fatalf("token-authorized request after rejection: %v", err)
	}

	c.mu.Lock()
	p := c.peers["agent-one"]
	p.PendingUntil = time.Now().Add(-time.Second)
	c.peers[p.ID] = p
	c.mu.Unlock()
	if err := c.Approve("agent-one", "abcdef12", func(string, []byte) ([]byte, error) { return nil, nil }); err == nil {
		t.Fatal("expired pending request was approved")
	}
	if p, ok := c.Peer("agent-one"); !ok || p.State != Expired {
		t.Fatalf("peer after expiry = %#v, exists=%v", p, ok)
	}
	if err := c.RequestEnrollment("agent-one", csr); err != nil {
		t.Fatalf("request after pending expiry: %v", err)
	}
	if p, ok := c.Peer("agent-one"); !ok || p.State != Pending {
		t.Fatalf("peer after re-request = %#v, exists=%v", p, ok)
	}
}

func TestEnrollmentWindowDurationBounds(t *testing.T) {
	c := NewCoordinator()
	for _, duration := range []time.Duration{0, -time.Second, time.Hour + time.Second} {
		if err := c.AllowEnrollmentRequests(duration); err == nil {
			t.Fatalf("AllowEnrollmentRequests(%s) unexpectedly succeeded", duration)
		}
	}
}
