package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"commandcenter/internal/coordinator"
)

func TestTokenFreeEnrollmentRequiresOwnerWindow(t *testing.T) {
	c := coordinator.NewCoordinator()
	agents := Agents(c)
	admin := Admin(c, nil, nil, nil)
	address := 0
	request := func(handler http.Handler, path, body string) *httptest.ResponseRecorder {
		address++
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2." + string(rune('0'+address)) + ":1234"
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	closed := request(agents, "/v1/enroll/request", `{"DeviceID":"agent-a","CSR":"bm90LWEtY3Ny"}`)
	if closed.Code != http.StatusBadRequest || !strings.Contains(closed.Body.String(), "closed") {
		t.Fatalf("closed request status=%d body=%s", closed.Code, closed.Body.String())
	}
	opened := request(admin, "/v1/admin/allow-requests", `{"Value":"5m"}`)
	if opened.Code != http.StatusOK {
		t.Fatalf("open window status=%d body=%s", opened.Code, opened.Body.String())
	}
	invalidCSR := request(agents, "/v1/enroll/request", `{"DeviceID":"agent-a","CSR":"bm90LWEtY3Ny"}`)
	if invalidCSR.Code != http.StatusBadRequest || !strings.Contains(invalidCSR.Body.String(), "invalid certificate request") {
		t.Fatalf("invalid CSR status=%d body=%s", invalidCSR.Code, invalidCSR.Body.String())
	}
}
