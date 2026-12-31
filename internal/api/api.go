// Package api is the coordinator's HTTP interface.
package api

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"commandcenter/internal/capability"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/identity"
	"commandcenter/internal/protocol"
)

type Hello struct {
	DeviceID, Name, OS string
	Capabilities       []capability.Manifest
}

type Submit struct{ Text string }

type Enrollment struct {
	Token, DeviceID string
	CSR             []byte
}

type EnrollmentRequest struct {
	DeviceID string
	CSR      []byte
}

type Certificate struct{ DER []byte }

type Action struct{ DeviceID, Value string }

type Reply struct {
	Command *command.Command       `json:",omitempty"`
	Result  *command.CommandResult `json:",omitempty"`
	Devices any                    `json:",omitempty"`
	Error   string                 `json:",omitempty"`
}

// guard requires JSON and limits request size. Access to the owner API is
// controlled by the permissions of the socket it is served on.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.ContentLength != 0 && r.Header.Get("Content-Type") != "application/json" {
			write(w, http.StatusUnsupportedMediaType, Reply{Error: "content type must be application/json"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func post[T any](mux *http.ServeMux, path string, handle func(T, *http.Request) error) {
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		var body T
		err := json.NewDecoder(r.Body).Decode(&body)
		if err == nil {
			err = handle(body, r)
		}
		if err != nil {
			write(w, http.StatusBadRequest, Reply{Error: err.Error()})
			return
		}
		write(w, http.StatusOK, Reply{})
	})
}

// Agents serves devices over TLS. Every /agent route needs the certificate of
// an approved device, and the device ID always comes from that certificate.
func Agents(c *coordinator.Coordinator) http.Handler {
	mux := http.NewServeMux()
	limiter := enrollmentLimiter{last: make(map[string]time.Time)}

	post(mux, "/v1/enroll", func(e Enrollment, _ *http.Request) error {
		return c.Enroll(e.Token, e.DeviceID, e.CSR)
	})
	post(mux, "/v1/enroll/request", func(e EnrollmentRequest, r *http.Request) error {
		ip := r.RemoteAddr
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
		if !limiter.allow(ip) {
			return errors.New("too many enrollment requests from this address; wait a few seconds and retry")
		}
		return c.RequestEnrollment(e.DeviceID, e.CSR)
	})
	// Certificates are public, and useless without the matching private key.
	mux.HandleFunc("GET /v1/enroll/{device}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := c.Peer(r.PathValue("device"))
		if ok && p.State == coordinator.Expired {
			write(w, http.StatusGone, Reply{Error: "pending enrollment expired; submit a new request"})
			return
		}
		if !ok || p.State != coordinator.Approved {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		write(w, http.StatusOK, Certificate{p.Certificate})
	})

	post(mux, "/v1/agent/hello", func(h Hello, r *http.Request) error {
		if h.DeviceID != deviceOf(r) {
			return errors.New("device ID does not match certificate")
		}
		return c.Connect(h.DeviceID, h.Name, h.OS, h.Capabilities)
	})
	post(mux, "/v1/agent/response", func(v protocol.CommandResponse, r *http.Request) error {
		return c.HandleCommandResponse(deviceOf(r), v)
	})
	post(mux, "/v1/agent/progress", func(v protocol.CommandProgress, r *http.Request) error {
		return c.HandleCommandProgress(deviceOf(r), v)
	})
	post(mux, "/v1/agent/result", func(v protocol.CommandResult, r *http.Request) error {
		return c.HandleCommandResult(deviceOf(r), v)
	})
	mux.HandleFunc("GET /v1/agent/next", func(w http.ResponseWriter, r *http.Request) {
		cmd, ok, err := c.NextCommand(deviceOf(r))
		switch {
		case err != nil:
			write(w, http.StatusBadRequest, Reply{Error: err.Error()})
		case !ok:
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, http.StatusOK, protocol.NewCommandRequest(cmd))
		}
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/agent/") {
			if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || !c.Trusted(deviceOf(r), r.TLS.PeerCertificates[0].Raw) {
				write(w, http.StatusUnauthorized, Reply{Error: "device is not trusted"})
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		mux.ServeHTTP(w, r)
	})
}

type enrollmentLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *enrollmentLimiter) allow(address string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if previous, ok := l.last[address]; ok && now.Sub(previous) < 5*time.Second {
		return false
	}
	if len(l.last) >= 4096 {
		for address, previous := range l.last {
			if now.Sub(previous) > time.Minute {
				delete(l.last, address)
			}
		}
		if len(l.last) >= 4096 {
			return false
		}
	}
	l.last[address] = now
	return true
}

func deviceOf(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return r.TLS.PeerCertificates[0].Subject.CommonName
}

// Admin is the owner's interface. Serve it only on a protected local socket.
// join, if not nil, turns a token into the string an agent pairs with.
func Admin(c *coordinator.Coordinator, ca *identity.CA, join func(token string) string, backup func() (string, error)) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /v1/admin/token", func(w http.ResponseWriter, r *http.Request) {
		token, err := c.NewToken(10 * time.Minute)
		if err != nil {
			write(w, http.StatusInternalServerError, Reply{Error: err.Error()})
			return
		}
		reply := map[string]string{"Token": token, "CAFingerprint": ca.Fingerprint()}
		if join != nil {
			reply["Join"] = join(token)
		}
		write(w, http.StatusOK, reply)
	})
	mux.HandleFunc("GET /v1/admin/peers", func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, c.Peers())
	})
	mux.HandleFunc("GET /v1/admin/capabilities", func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, c.Capabilities(r.URL.Query().Get("device")))
	})
	mux.HandleFunc("GET /v1/admin/history", func(w http.ResponseWriter, r *http.Request) {
		list := c.ListCommands()
		slices.SortFunc(list, func(a, b command.Command) int { return b.CreatedAt.Compare(a.CreatedAt) })
		write(w, http.StatusOK, list[:min(len(list), 20)])
	})
	post(mux, "/v1/admin/cancel", func(a Action, _ *http.Request) error { return c.CancelCommand(a.DeviceID) })
	mux.HandleFunc("POST /v1/admin/backup", func(w http.ResponseWriter, r *http.Request) {
		if backup == nil {
			write(w, http.StatusNotImplemented, Reply{Error: "backup is not available"})
			return
		}
		path, err := backup()
		if err != nil {
			write(w, http.StatusInternalServerError, Reply{Error: err.Error()})
			return
		}
		write(w, http.StatusOK, map[string]string{"Path": path})
	})
	post(mux, "/v1/admin/approve", func(a Action, _ *http.Request) error {
		return c.Approve(a.DeviceID, a.Value, ca.SignDevice)
	})
	post(mux, "/v1/admin/reject", func(a Action, _ *http.Request) error {
		return c.RejectEnrollment(a.DeviceID)
	})
	post(mux, "/v1/admin/allow-requests", func(a Action, _ *http.Request) error {
		duration, err := time.ParseDuration(a.Value)
		if err != nil {
			return errors.New("request window must be a duration such as 5m")
		}
		return c.AllowEnrollmentRequests(duration)
	})
	post(mux, "/v1/admin/revoke", func(a Action, _ *http.Request) error { return c.Revoke(a.DeviceID) })
	post(mux, "/v1/admin/grant", func(a Action, _ *http.Request) error { return c.SetGrant(a.DeviceID, a.Value, true) })
	post(mux, "/v1/admin/ungrant", func(a Action, _ *http.Request) error { return c.SetGrant(a.DeviceID, a.Value, false) })

	mux.HandleFunc("POST /v1/commands", func(w http.ResponseWriter, r *http.Request) {
		var s Submit
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			write(w, http.StatusBadRequest, Reply{Error: err.Error()})
			return
		}
		parsed, err := command.ParseRequest(s.Text)
		if err != nil {
			write(w, http.StatusBadRequest, Reply{Error: err.Error()})
			return
		}
		// The coordinator already knows about devices, so no agent is involved.
		if parsed.Domain == "device" {
			if parsed.Operation == "list" {
				write(w, http.StatusOK, Reply{Devices: c.ListDevices()})
				return
			}
			d, err := c.GetDevice(parsed.TargetDevice)
			if err != nil {
				write(w, http.StatusNotFound, Reply{Error: err.Error()})
				return
			}
			write(w, http.StatusOK, Reply{Devices: d})
			return
		}
		cmd, err := c.CreateCommand(parsed)
		if err != nil {
			write(w, http.StatusBadRequest, Reply{Error: err.Error()})
			return
		}
		// A dispatch failure is visible in the command's status and reason.
		dispatchErr := c.PrepareCommandDispatch(cmd.ID)
		cmd, _ = c.GetCommand(cmd.ID)
		reply := Reply{Command: &cmd}
		if dispatchErr != nil {
			reply.Error = dispatchErr.Error()
		}
		write(w, http.StatusOK, reply)
	})

	mux.HandleFunc("GET /v1/commands/{id}", func(w http.ResponseWriter, r *http.Request) {
		cmd, err := c.GetCommand(r.PathValue("id"))
		if err != nil {
			write(w, http.StatusNotFound, Reply{Error: err.Error()})
			return
		}
		reply := Reply{Command: &cmd}
		if result, err := c.GetResult(cmd.ID); err == nil {
			reply.Result = &result
		}
		write(w, http.StatusOK, reply)
	})

	return guard(mux)
}
