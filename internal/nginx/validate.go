package nginx

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// What may reach a file path or the rendered config.
//
// The daemon writes these files as root. A domain is used as a file name under
// sites-available, so "../../cron.d/x" used to be a root-owned file anywhere on
// the box and "../../shadow" a way to read one back. The other fields are
// placed into the config as they arrive, where a newline or a brace ends the
// directive they were meant for and starts one the caller chose.
//
// Custom snippets are not checked here. They are nginx configuration by
// design, and `nginx -t` is what judges them.

// domainPattern accepts host names, wildcard host names and the catch-all "_".
// No slash, no "..", nothing nginx would read as syntax.
var domainPattern = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,62}))*$`)

func validDomain(domain string) bool {
	return len(domain) <= 253 && domainPattern.MatchString(domain)
}

var phpVersionPattern = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}$`)

// validPath accepts an absolute, already-clean path with no character that
// means something to nginx.
func validPath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}

	return !strings.ContainsAny(path, " \t\r\n;{}\"'`$\\#\x00")
}

func validateApplyRequest(req *ApplyRequest) error {
	if !validDomain(req.PrimaryDomain) {
		return fmt.Errorf("invalid primary domain: %q", req.PrimaryDomain)
	}

	for _, domain := range req.Domains {
		if !validDomain(domain) {
			return fmt.Errorf("invalid domain: %q", domain)
		}
	}

	if req.RootDirectory != "" && !validPath(req.RootDirectory) {
		return fmt.Errorf("invalid root directory: %q", req.RootDirectory)
	}

	if req.ErrorLog != "" && !validPath(req.ErrorLog) {
		return fmt.Errorf("invalid error log path: %q", req.ErrorLog)
	}

	if req.PHPVersion != "" && !phpVersionPattern.MatchString(req.PHPVersion) {
		return fmt.Errorf("invalid php version: %q", req.PHPVersion)
	}

	if req.SSL != nil && req.SSL.Enabled {
		if !validPath(req.SSL.CertPath) || !validPath(req.SSL.KeyPath) {
			return fmt.Errorf("invalid ssl certificate path")
		}
	}

	return nil
}
