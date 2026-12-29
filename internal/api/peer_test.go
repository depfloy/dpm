package api

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/depfloy/dpm/pkg/config"
)

func stubUsers(t *testing.T, users map[string]uint32) {
	t.Helper()

	oldUID, oldName := lookupUID, lookupUsername
	t.Cleanup(func() { lookupUID, lookupUsername = oldUID, oldName })

	lookupUID = func(name string) (uint32, error) {
		if uid, ok := users[name]; ok {
			return uid, nil
		}
		return 0, errors.New("unknown user")
	}

	lookupUsername = func(uid uint32) (string, error) {
		for name, id := range users {
			if id == uid {
				return name, nil
			}
		}
		return "", errors.New("unknown uid")
	}
}

func TestAuthorizeProcessUser(t *testing.T) {
	stubUsers(t, map[string]uint32{"root": 0, "depfloy": 1000, "other": 1001})

	tests := []struct {
		name     string
		caller   Caller
		user     string
		wantUser string
		wantErr  bool
	}{
		{"root may leave the user empty", Caller{UID: 0}, "", "", false},
		{"root may name any user", Caller{UID: 0}, "other", "other", false},
		{"empty user becomes the caller, never root", Caller{UID: 1000}, "", "depfloy", false},
		{"caller may name itself", Caller{UID: 1000}, "depfloy", "depfloy", false},
		{"caller may not ask for root", Caller{UID: 1000}, "root", "", true},
		{"caller may not ask for another user", Caller{UID: 1000}, "other", "", true},
		{"unknown user is refused", Caller{UID: 1000}, "ghost", "", true},
		{"caller with no account is refused", Caller{UID: 65534}, "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.ProcessConfig{User: tt.user}
			err := authorizeProcessUser(tt.caller, cfg)

			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}

			if err == nil && cfg.User != tt.wantUser {
				t.Fatalf("user = %q, want %q", cfg.User, tt.wantUser)
			}
		})
	}
}

func TestRequireCallerRefusesUnidentifiedRequests(t *testing.T) {
	reached := false
	handler := requireCaller(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))

	if rec.Code != http.StatusForbidden || reached {
		t.Fatalf("code = %d, reached = %v; want 403 and handler not reached", rec.Code, reached)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req = req.WithContext(WithCaller(req.Context(), Caller{UID: 1000}))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if !reached {
		t.Fatal("identified caller did not reach the handler")
	}
}

func TestConnContextReadsPeerCredentials(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "dpm.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	got := make(chan Caller, 1)
	server := &http.Server{
		ConnContext: ConnContext,
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			caller, _ := callerFrom(req.Context())
			got <- caller
		}),
	}
	go server.Serve(listener)
	defer server.Close()

	client := &http.Client{Transport: &http.Transport{
		Dial: func(string, string) (net.Conn, error) { return net.Dial("unix", socket) },
	}}

	resp, err := client.Get("http://dpm/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	caller := <-got
	if caller.UID != uint32(os.Getuid()) || caller.GID != uint32(os.Getgid()) {
		t.Fatalf("caller = %+v, want uid %d gid %d", caller, os.Getuid(), os.Getgid())
	}
}

func TestValidProcessName(t *testing.T) {
	valid := []string{"api", "project-12", "shop.example.com", "api:2", "queue_worker@1"}
	invalid := []string{"", "../etc", "a/b", "..", ".hidden", "a..b", "name with space", "a\x00b", "-flag"}

	for _, name := range valid {
		if !validProcessName(name) {
			t.Errorf("%q should be valid", name)
		}
	}

	for _, name := range invalid {
		if validProcessName(name) {
			t.Errorf("%q should be invalid", name)
		}
	}
}

func TestNonRootCallerCannotConfigureExecHealthCheck(t *testing.T) {
	stubUsers(t, map[string]uint32{"root": 0, "depfloy": 1000})

	exec := &config.ProcessConfig{User: "depfloy", HealthCheck: &config.HealthCheckConfig{Type: "exec", Command: "id"}}
	if err := authorizeProcessUser(Caller{UID: 1000}, exec); err == nil {
		t.Fatal("non-root caller configured an exec health check, which runs as root")
	}

	httpCheck := &config.ProcessConfig{User: "depfloy", HealthCheck: &config.HealthCheckConfig{Type: "http"}}
	if err := authorizeProcessUser(Caller{UID: 1000}, httpCheck); err != nil {
		t.Fatalf("http health check refused: %v", err)
	}

	if err := authorizeProcessUser(Caller{UID: 0}, exec); err != nil {
		t.Fatalf("root refused: %v", err)
	}
}

func TestUserIsStoredTrimmed(t *testing.T) {
	stubUsers(t, map[string]uint32{"depfloy": 1000})

	cfg := &config.ProcessConfig{User: " depfloy "}
	if err := authorizeProcessUser(Caller{UID: 1000}, cfg); err != nil {
		t.Fatal(err)
	}

	if cfg.User != "depfloy" {
		t.Fatalf("user = %q, want it trimmed", cfg.User)
	}
}

func TestRequireRoot(t *testing.T) {
	r := &Router{}

	for uid, want := range map[uint32]bool{0: true, 1000: false} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/nginx/apply", nil)
		req = req.WithContext(WithCaller(req.Context(), Caller{UID: uid}))
		rec := httptest.NewRecorder()

		if got := r.requireRoot(rec, req); got != want {
			t.Errorf("uid %d: requireRoot = %v, want %v", uid, got, want)
		}

		if !want && rec.Code != http.StatusForbidden {
			t.Errorf("uid %d: code = %d, want 403", uid, rec.Code)
		}
	}
}
