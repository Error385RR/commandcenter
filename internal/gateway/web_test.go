package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testOrigin = "http://localhost:8080"

func webTestHandler(t *testing.T) (http.Handler, string, *fakeOwner) {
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
	owner := &fakeOwner{}
	handler, err := NewWebHandler(newApplication(auth, owner), testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	return handler, credential, owner
}

func webRequest(handler http.Handler, method, path, body, cookie, csrf, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "localhost:8080"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	rw := httptest.NewRecorder()
	handler.ServeHTTP(rw, r)
	return rw
}

func TestWebLoginSessionAndCSRF(t *testing.T) {
	handler, credential, owner := webTestHandler(t)
	login := webRequest(handler, http.MethodPost, "/api/login", `{"credential":"`+credential+`"}`, "", "", testOrigin)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()
	if len(cookie) != 1 || !cookie[0].HttpOnly || !cookie[0].Secure || cookie[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe session cookie: %#v", cookie)
	}
	var session sessionView
	if err := json.Unmarshal(login.Body.Bytes(), &session); err != nil || session.CSRFToken == "" {
		t.Fatalf("invalid login session body %#v, %v", session, err)
	}
	if strings.Contains(login.Body.String(), cookie[0].Value) {
		t.Fatal("session bearer token was exposed in the response")
	}
	blocked := webRequest(handler, http.MethodPost, "/api/commands", `{"text":"device list"}`, cookie[0].Value, "wrong", testOrigin)
	if blocked.Code != http.StatusForbidden || len(owner.calls) != 0 {
		t.Fatalf("bad CSRF request status=%d owner calls=%v", blocked.Code, owner.calls)
	}
	allowed := webRequest(handler, http.MethodPost, "/api/commands", `{"text":"device list"}`, cookie[0].Value, session.CSRFToken, testOrigin)
	if allowed.Code != http.StatusOK || len(owner.calls) != 1 {
		t.Fatalf("valid command status=%d owner calls=%v body=%s", allowed.Code, owner.calls, allowed.Body.String())
	}
}

func TestWebRejectsWrongOriginAndServesEmbeddedUI(t *testing.T) {
	handler, credential, _ := webTestHandler(t)
	badOrigin := webRequest(handler, http.MethodPost, "/api/login", `{"credential":"`+credential+`"}`, "", "", "http://evil.example")
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("wrong origin status = %d", badOrigin.Code)
	}
	badHost := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"credential":"`+credential+`"}`))
	badHost.Host = "evil.example"
	badHost.Header.Set("Origin", testOrigin)
	badHost.Header.Set("Content-Type", "application/json")
	badHostResult := httptest.NewRecorder()
	handler.ServeHTTP(badHostResult, badHost)
	if badHostResult.Code != http.StatusForbidden {
		t.Fatalf("wrong host status = %d", badHostResult.Code)
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "CommandCenter Gateway") || page.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("embedded UI response status=%d headers=%v", page.Code, page.Header())
	}
}

func TestWebLoginRateLimit(t *testing.T) {
	handler, _, _ := webTestHandler(t)
	for i := 0; i < 5; i++ {
		response := webRequest(handler, http.MethodPost, "/api/login", `{"credential":"invalid"}`, "", "", testOrigin)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d", i+1, response.Code)
		}
	}
	limited := webRequest(handler, http.MethodPost, "/api/login", `{"credential":"invalid"}`, "", "", testOrigin)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth login attempt status=%d", limited.Code)
	}
}
