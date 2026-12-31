// Package identity holds the coordinator's certificate authority and the TLS
// settings shared by the coordinator and agents.
package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// ServerName is the name in every coordinator certificate. Agents check it
// instead of an IP, so the coordinator's address can change.
const ServerName = "coordinator"

type CA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// Fingerprint is the hex SHA-256 of DER bytes.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func (ca *CA) Fingerprint() string { return Fingerprint(ca.cert.Raw) }

func template(name string, lifetime time.Duration) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	return &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(lifetime),
	}, nil
}

// WriteKey stores a private key readable only by its owner.
func WriteKey(path string, key *ecdsa.PrivateKey) error {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
}

func NewKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

// LoadOrCreateCA reads the CA from dir, creating it on first use. A damaged or
// partial CA is an error, so existing device certificates are never orphaned.
func LoadOrCreateCA(dir string) (*CA, error) {
	certPath, keyPath := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err == nil {
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
		if err != nil || !ok {
			return nil, errors.New("invalid CA files")
		}
		return &CA{cert, key}, nil
	}
	for _, p := range []string{certPath, keyPath} {
		if _, statErr := os.Stat(p); !errors.Is(statErr, fs.ErrNotExist) {
			return nil, err
		}
	}
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	t, err := template("CommandCenter CA", 10*365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	t.IsCA, t.BasicConstraintsValid, t.KeyUsage = true, true, x509.KeyUsageCertSign
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := WriteKey(keyPath, key); err != nil {
		return nil, err
	}
	return &CA{cert, key}, os.WriteFile(certPath, PEM(der), 0o644)
}

func PEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// ServerConfig issues a server certificate. Client certificates are optional at
// the TLS layer so that enrollment can happen; handlers require them.
func (ca *CA) ServerConfig() (*tls.Config, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	t, err := template(ServerName, 365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	t.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	t.DNSNames = []string{ServerName}
	der, err := x509.CreateCertificate(rand.Reader, t, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key}},
		ClientCAs:    pool,
		ClientAuth:   tls.VerifyClientCertIfGiven,
	}, nil
}

// SignDevice issues a client certificate. Only the public key is taken from the
// request; the name is the one the owner approved.
func (ca *CA) SignDevice(deviceID string, csrDER []byte) ([]byte, error) {
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, err
	}
	t, err := template(deviceID, 365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	t.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	t.KeyUsage = x509.KeyUsageDigitalSignature
	return x509.CreateCertificate(rand.Reader, t, ca.cert, csr.PublicKey, ca.key)
}

// PinnedConfig trusts only a server whose chain ends at the CA with the given
// fingerprint. The system root store is deliberately not used.
func PinnedConfig(caFingerprint, serverName string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		ServerName:         serverName,
		InsecureSkipVerify: true, // replaced by VerifyConnection below
		VerifyConnection: func(s tls.ConnectionState) error {
			roots := x509.NewCertPool()
			found := false
			for _, c := range s.PeerCertificates {
				if Fingerprint(c.Raw) == caFingerprint {
					roots.AddCert(c)
					found = true
				}
			}
			if !found {
				return errors.New("coordinator CA does not match the pinned fingerprint")
			}
			_, err := s.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, DNSName: serverName})
			return err
		},
	}
}
