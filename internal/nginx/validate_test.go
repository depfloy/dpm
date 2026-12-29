package nginx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidDomain(t *testing.T) {
	valid := []string{"example.com", "www.example.com", "*.example.com", "_", "xn--mnchen-3ya.de", "a_b.example.com", "localhost"}
	invalid := []string{"", "../../etc/shadow", "..", "a/b", "example.com;", "example.com\nserver_name x", "a b", ".example.com", "example..com", "{}"}

	for _, domain := range valid {
		if !validDomain(domain) {
			t.Errorf("%q should be valid", domain)
		}
	}

	for _, domain := range invalid {
		if validDomain(domain) {
			t.Errorf("%q should be invalid", domain)
		}
	}
}

func TestShowAndRemoveCannotLeaveTheConfigDirectory(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "nginx")
	if err := os.MkdirAll(filepath.Join(configDir, "sites-available"), 0o755); err != nil {
		t.Fatal(err)
	}

	secret := filepath.Join(root, "secret")
	if err := os.WriteFile(secret, []byte("root only"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewManager(configDir, "true", nil)

	if out, err := m.Show("../../secret"); err == nil {
		t.Fatalf("Show left the config directory and returned %q", out)
	}

	if result := m.Remove("../../secret"); result.Status != "error" {
		t.Fatalf("Remove accepted a traversal: %+v", result)
	}

	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("file outside the config directory was removed: %v", err)
	}
}

func TestApplyRejectsUnsafeFields(t *testing.T) {
	m := NewManager(t.TempDir(), "true", nil)

	requests := map[string]*ApplyRequest{
		"traversal in primary domain": {PrimaryDomain: "../../cron.d/x", Type: "php"},
		"directive in domain list":    {PrimaryDomain: "example.com", Domains: []string{"a.com; include /etc/shadow"}, Type: "php"},
		"newline in root directory":   {PrimaryDomain: "example.com", RootDirectory: "/var/www\n}", Type: "php"},
		"relative error log":          {PrimaryDomain: "example.com", ErrorLog: "../x.log", Type: "php"},
		"php version with a path":     {PrimaryDomain: "example.com", PHPVersion: "8.3/../../x", Type: "php"},
		"ssl path with a directive":   {PrimaryDomain: "example.com", SSL: &SSLConfig{Enabled: true, CertPath: "/a;", KeyPath: "/b"}, Type: "php"},
	}

	for name, req := range requests {
		t.Run(name, func(t *testing.T) {
			if result := m.Apply(req); result.Status != "error" {
				t.Fatalf("accepted: %+v", result)
			}
		})
	}
}
