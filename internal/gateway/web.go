package gateway

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"commandcenter/internal/api"
)

const sessionCookie = "cc_gateway"

//go:embed webassets/*
var webAssets embed.FS

type webHandler struct {
	app    *Application
	origin string
	limit  *rateLimiter
	mux    *http.ServeMux
}

func NewWebHandler(app *Application, allowedOrigin string) (http.Handler, error) {
	u, err := url.Parse(allowedOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("gateway origin must be an http(s) origin without a path")
	}
	origin := u.Scheme + "://" + u.Host
	w := &webHandler{app: app, origin: origin, limit: newRateLimiter(), mux: http.NewServeMux()}
	w.routes()
	return w.securityHeaders(w.mux), nil
}

func NewWebServer(app *Application, address, allowedOrigin string) (*http.Server, error) {
	handler, err := NewWebHandler(app, allowedOrigin)
	if err != nil {
		return nil, err
	}
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}, nil
}

func (w *webHandler) routes() {
	w.mux.HandleFunc("POST /api/login", w.login)
	w.mux.HandleFunc("GET /api/session", w.session)
	w.mux.HandleFunc("POST /api/logout", w.logout)
	w.mux.HandleFunc("GET /api/devices", w.devices)
	w.mux.HandleFunc("GET /api/devices/{id}", w.device)
	w.mux.HandleFunc("GET /api/devices/{id}/capabilities", w.capabilities)
	w.mux.HandleFunc("GET /api/peers", w.peers)
	w.mux.HandleFunc("GET /api/history", w.history)
	w.mux.HandleFunc("GET /api/audit", w.audit)
	w.mux.HandleFunc("GET /api/commands/{id}", w.command)
	w.mux.HandleFunc("POST /api/commands", w.submit)
	w.mux.HandleFunc("POST /api/commands/{id}/cancel", w.cancel)
	w.mux.HandleFunc("POST /api/peers/{id}/approve", w.approve)
	w.mux.HandleFunc("POST /api/peers/{id}/reject", w.rejectEnrollment)
	w.mux.HandleFunc("POST /api/peers/{id}/revoke", w.revoke)
	w.mux.HandleFunc("POST /api/devices/{id}/capabilities/{name}/grant", w.grant)
	w.mux.HandleFunc("POST /api/devices/{id}/capabilities/{name}/revoke", w.ungrant)
	w.mux.HandleFunc("POST /api/pairing", w.pairing)
	w.mux.HandleFunc("POST /api/backup", w.backup)
	w.mux.HandleFunc("GET /api/principals", w.principals)
	w.mux.HandleFunc("POST /api/principals", w.createPrincipal)
	w.mux.HandleFunc("DELETE /api/principals/{id}", w.revokePrincipal)
	assets, _ := fs.Sub(webAssets, "webassets")
	w.mux.Handle("GET /", http.FileServer(http.FS(assets)))
}

func (w *webHandler) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		rw.Header().Set("X-Frame-Options", "DENY")
		rw.Header().Set("Referrer-Policy", "no-referrer")
		rw.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			rw.Header().Set("Cache-Control", "no-store")
			if !w.limit.Allow(clientIP(r.RemoteAddr), 240, time.Minute) {
				writeJSON(rw, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
				return
			}
		}
		next.ServeHTTP(rw, r)
	})
}

func (w *webHandler) originValid(r *http.Request) bool {
	if r.Header.Get("Origin") != w.origin {
		return false
	}
	u, err := url.Parse(w.origin)
	return err == nil && strings.EqualFold(r.Host, u.Host)
}

func (w *webHandler) login(rw http.ResponseWriter, r *http.Request) {
	if !w.originValid(r) {
		writeJSON(rw, http.StatusForbidden, map[string]string{"error": "origin rejected"})
		return
	}
	if !w.limit.Allow("login:"+clientIP(r.RemoteAddr), 5, time.Minute) {
		writeJSON(rw, http.StatusTooManyRequests, map[string]string{"error": "login rate limit exceeded"})
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4096)
	var input struct {
		Credential string `json:"credential"`
	}
	if err := decodeJSON(rw, r, &input); err != nil || input.Credential == "" {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid login request"})
		return
	}
	session, err := w.app.Login(input.Credential)
	if err != nil {
		writeJSON(rw, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	w.setSessionCookie(rw, session)
	writeJSON(rw, http.StatusOK, publicSession(session))
}

func (w *webHandler) session(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.currentSession(r)
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, map[string]string{"error": "login required"})
		return
	}
	writeJSON(rw, http.StatusOK, publicSession(session))
}

func (w *webHandler) logout(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	if err := w.app.Logout(session.Token); err != nil {
		writeAppError(rw, err)
		return
	}
	http.SetCookie(rw, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	rw.WriteHeader(http.StatusNoContent)
}

type sessionView struct {
	Principal Principal `json:"principal"`
	CSRFToken string    `json:"csrf_token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func publicSession(session Session) sessionView {
	return sessionView{Principal: session.Principal, CSRFToken: session.CSRFToken, ExpiresAt: session.ExpiresAt}
}

func (w *webHandler) currentSession(r *http.Request) (Session, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return Session{}, false
	}
	session, err := w.app.auth.Session(cookie.Value)
	return session, err == nil
}

func (w *webHandler) mutationSession(rw http.ResponseWriter, r *http.Request) (Session, bool) {
	if !w.originValid(r) {
		writeJSON(rw, http.StatusForbidden, map[string]string{"error": "origin rejected"})
		return Session{}, false
	}
	session, ok := w.currentSession(r)
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, map[string]string{"error": "login required"})
		return Session{}, false
	}
	if err := w.app.ValidateCSRF(session.Token, r.Header.Get("X-CSRF-Token")); err != nil {
		writeJSON(rw, http.StatusForbidden, map[string]string{"error": "CSRF validation failed"})
		return Session{}, false
	}
	return session, true
}

func (w *webHandler) readSession(rw http.ResponseWriter, r *http.Request) (Session, bool) {
	session, ok := w.currentSession(r)
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, map[string]string{"error": "login required"})
	}
	return session, ok
}

func (w *webHandler) devices(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.ListDevices(r.Context(), session.Token)
	writeResult(rw, result, err)
}

func (w *webHandler) device(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.GetDevice(r.Context(), session.Token, r.PathValue("id"))
	writeResult(rw, result, err)
}

func (w *webHandler) capabilities(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.Capabilities(r.Context(), session.Token, r.PathValue("id"))
	writeResult(rw, result, err)
}

func (w *webHandler) peers(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.ListPeers(r.Context(), session.Token)
	writeResult(rw, result, err)
}

func (w *webHandler) history(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.History(r.Context(), session.Token)
	writeResult(rw, result, err)
}

func (w *webHandler) audit(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.AuditEntries(session.Token)
	writeResult(rw, result, err)
}

func (w *webHandler) command(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.GetCommand(r.Context(), session.Token, r.PathValue("id"))
	writeResult(rw, result, err)
}

func (w *webHandler) submit(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	var input api.Submit
	if err := decodeJSON(rw, r, &input); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid command request"})
		return
	}
	result, err := w.app.SubmitCommand(r.Context(), session.Token, input.Text)
	writeResult(rw, result, err)
}

func (w *webHandler) cancel(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	writeResult(rw, nil, w.app.CancelCommand(r.Context(), session.Token, r.PathValue("id")))
}

func (w *webHandler) approve(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	var input struct {
		KeyPrefix string `json:"key_prefix"`
		Confirmed bool   `json:"confirmed"`
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4096)
	if err := decodeJSON(rw, r, &input); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid approval request"})
		return
	}
	writeResult(rw, nil, w.app.ApproveDevice(r.Context(), session.Token, r.PathValue("id"), input.KeyPrefix, input.Confirmed))
}

func (w *webHandler) rejectEnrollment(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	var input struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeJSON(rw, r, &input); err != nil {
		writeAppError(rw, err)
		return
	}
	writeResult(rw, nil, w.app.RejectEnrollment(r.Context(), session.Token, r.PathValue("id"), input.Confirmed))
}

func (w *webHandler) revoke(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	writeResult(rw, nil, w.app.RevokeDevice(r.Context(), session.Token, r.PathValue("id"), confirmed))
}

func (w *webHandler) grant(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	writeResult(rw, nil, w.app.GrantCapability(r.Context(), session.Token, r.PathValue("id"), r.PathValue("name"), confirmed))
}

func (w *webHandler) ungrant(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	writeResult(rw, nil, w.app.RevokeCapability(r.Context(), session.Token, r.PathValue("id"), r.PathValue("name"), confirmed))
}

func (w *webHandler) pairing(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	result, err := w.app.CreatePairing(r.Context(), session.Token, confirmed)
	writeResult(rw, result, err)
}

func (w *webHandler) backup(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	result, err := w.app.CreateBackup(r.Context(), session.Token, confirmed)
	writeResult(rw, result, err)
}

func (w *webHandler) principals(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.readSession(rw, r)
	if !ok {
		return
	}
	result, err := w.app.Principals(session.Token)
	writeResult(rw, result, err)
}

func (w *webHandler) createPrincipal(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4096)
	var input struct{ ID, Role string }
	if err := decodeJSON(rw, r, &input); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid principal request"})
		return
	}
	credential, err := w.app.CreatePrincipal(session.Token, input.ID, input.Role)
	if err != nil {
		writeAppError(rw, err)
		return
	}
	writeJSON(rw, http.StatusCreated, map[string]string{"credential": credential})
}

func (w *webHandler) revokePrincipal(rw http.ResponseWriter, r *http.Request) {
	session, ok := w.mutationSession(rw, r)
	if !ok {
		return
	}
	confirmed, err := confirmation(rw, r)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]string{"error": "invalid confirmation"})
		return
	}
	writeResult(rw, nil, w.app.RevokePrincipal(session.Token, r.PathValue("id"), confirmed))
}

func (w *webHandler) setSessionCookie(rw http.ResponseWriter, session Session) {
	maxAge := int(time.Until(session.ExpiresAt).Seconds())
	http.SetCookie(rw, &http.Cookie{Name: sessionCookie, Value: session.Token, Path: "/", Expires: session.ExpiresAt, MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func confirmation(rw http.ResponseWriter, r *http.Request) (bool, error) {
	r.Body = http.MaxBytesReader(rw, r.Body, 4096)
	var input struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeJSON(rw, r, &input); err != nil {
		return false, err
	}
	return input.Confirmed, nil
}

func decodeJSON(rw http.ResponseWriter, r *http.Request, out any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errors.New("content type must be application/json")
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func writeResult(rw http.ResponseWriter, result any, err error) {
	if err != nil {
		writeAppError(rw, err)
		return
	}
	if result == nil {
		rw.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(rw, http.StatusOK, result)
}

func writeAppError(rw http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if err.Error() == "permission denied" {
		status = http.StatusForbidden
	}
	if strings.Contains(err.Error(), "session is invalid or expired") {
		status = http.StatusUnauthorized
	}
	writeJSON(rw, status, map[string]string{"error": err.Error()})
}

func writeJSON(rw http.ResponseWriter, status int, result any) {
	rw.Header().Set("Content-Type", "application/json; charset=utf-8")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(result)
}

func clientIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err == nil {
		return host
	}
	return remote
}

type rateLimiter struct {
	mu      sync.Mutex
	entries map[string]rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter() *rateLimiter { return &rateLimiter{entries: map[string]rateWindow{}} }

func (l *rateLimiter) Allow(key string, maximum int, interval time.Duration) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	window := l.entries[key]
	if now.Sub(window.start) >= interval {
		window = rateWindow{start: now}
	}
	if window.count >= maximum {
		l.entries[key] = window
		return false
	}
	window.count++
	l.entries[key] = window
	if len(l.entries) > 4096 {
		for entryKey, entry := range l.entries {
			if now.Sub(entry.start) > 2*time.Minute {
				delete(l.entries, entryKey)
			}
		}
	}
	return true
}
