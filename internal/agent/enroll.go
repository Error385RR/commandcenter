package agent

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"commandcenter/internal/api"
	"commandcenter/internal/identity"
)

const dialTimeout = 3 * time.Second

func tlsDialer(cfg *tls.Config) *tls.Dialer { return &tls.Dialer{Config: cfg} }

func client(cfg *tls.Config) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}}
}

// Enroll sends a signing request, reports its fingerprint and waits for the
// owner to approve it. The private key never leaves this machine.
func Enroll(ctx context.Context, server, caFingerprint, token, deviceID, dir string, show func(keyFingerprint string)) error {
	return enroll(ctx, server, caFingerprint, token, deviceID, dir, show)
}

// EnrollPending requests approval directly when the coordinator's CA pin is
// already trusted. It does not grant access or skip owner approval.
func EnrollPending(ctx context.Context, server, caFingerprint, deviceID, dir string, show func(keyFingerprint string)) error {
	return enroll(ctx, server, caFingerprint, "", deviceID, dir, show)
}

func enroll(ctx context.Context, server, caFingerprint, token, deviceID, dir string, show func(keyFingerprint string)) error {
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" {
		return errors.New("server must be an https URL")
	}
	key, err := identity.NewKey()
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return err
	}
	a := &Agent{BaseURL: server, Client: client(identity.PinnedConfig(caFingerprint, identity.ServerName))}
	path, request := "/v1/enroll", any(api.Enrollment{Token: token, DeviceID: deviceID, CSR: csr})
	if token == "" {
		path, request = "/v1/enroll/request", api.EnrollmentRequest{DeviceID: deviceID, CSR: csr}
	}
	if _, err := a.call(ctx, "POST", path, request, nil); err != nil {
		return err
	}
	show(identity.Fingerprint(csr))
	for {
		var cert api.Certificate
		code, err := a.call(ctx, "GET", "/v1/enroll/"+deviceID, nil, &cert)
		if err != nil {
			return err
		}
		if code == http.StatusOK {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			if err := identity.WriteKey(filepath.Join(dir, "device.key"), key); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "device.crt"), identity.PEM(cert.DER), 0o644)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Credentials loads the certificate saved by Enroll.
func Credentials(server, caFingerprint, dir string) (*http.Client, string, error) {
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" {
		return nil, "", errors.New("server must be an https URL")
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "device.crt"), filepath.Join(dir, "device.key"))
	if err != nil {
		return nil, "", err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, "", err
	}
	cfg := identity.PinnedConfig(caFingerprint, identity.ServerName)
	cfg.Certificates = []tls.Certificate{pair}
	return client(cfg), leaf.Subject.CommonName, nil
}
