package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/depfloy/dpm/pkg/config"
)

// Who is on the other end of the socket.
//
// The daemon runs as root and does what the socket tells it: start a command,
// write an nginx config, read a file back. Nothing asked who was calling, and
// the socket was world-writable, so any local process — a customer's web
// application included — could have a command run as root by posting a process
// config with no user in it.
//
// The kernel already knows the caller. SO_PEERCRED returns the uid and gid the
// peer had when it connected, and unlike anything in the request it cannot be
// forged. That is the identity every rule below is written against.

// Caller is the identity of the process connected to the socket.
type Caller struct {
	UID uint32
	GID uint32
}

// IsRoot reports whether the caller is root, the only caller allowed to start a
// process as a user other than itself.
func (c Caller) IsRoot() bool {
	return c.UID == 0
}

type callerKey struct{}

// ConnContext records the peer credentials of a new connection. It is installed
// as http.Server.ConnContext, so the lookup happens once per connection, not
// once per request.
//
// A connection whose credentials cannot be read is left without a caller, and
// requireCaller refuses it. Failing open here would turn a kernel quirk into
// root for whoever found it.
func ConnContext(ctx context.Context, conn net.Conn) context.Context {
	caller, err := peerCaller(conn)
	if err != nil {
		return ctx
	}

	return context.WithValue(ctx, callerKey{}, caller)
}

// WithCaller returns a context carrying the given caller. Tests use it in place
// of a real socket.
func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

func callerFrom(ctx context.Context) (Caller, bool) {
	caller, ok := ctx.Value(callerKey{}).(Caller)
	return caller, ok
}

func peerCaller(conn net.Conn) (Caller, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return Caller{}, errors.New("not a unix socket connection")
	}

	raw, err := unixConn.SyscallConn()
	if err != nil {
		return Caller{}, err
	}

	var cred *syscall.Ucred
	var credErr error

	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return Caller{}, err
	}

	if credErr != nil {
		return Caller{}, credErr
	}

	return Caller{UID: cred.Uid, GID: cred.Gid}, nil
}

// requireCaller refuses any request that did not arrive with peer credentials.
func requireCaller(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, ok := callerFrom(req.Context()); !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"status":"error","error":"caller could not be identified"}`)
			return
		}

		next.ServeHTTP(w, req)
	})
}

// lookupUID resolves a user name to its uid. A variable so tests can run
// without the named user existing on the machine.
var lookupUID = func(username string) (uint32, error) {
	target, err := user.Lookup(username)
	if err != nil {
		return 0, err
	}

	uid, err := strconv.ParseUint(target.Uid, 10, 32)
	if err != nil {
		return 0, err
	}

	return uint32(uid), nil
}

// lookupUsername resolves a uid to its user name.
var lookupUsername = func(uid uint32) (string, error) {
	target, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return "", err
	}

	return target.Username, nil
}

// authorizeProcessUser decides which user a process config may run as, and
// fills the user in when the caller left it out.
//
// Root may ask for anything, including nothing — an empty user from root keeps
// the old behaviour, because root starting a root process gains nothing.
//
// Anyone else gets a process that runs as themselves. An empty user becomes the
// caller's own name rather than an error: Depfloy has always sent one, but a
// hand-written config without it should start as the person who wrote it, not
// fail and not run as root. Asking for a different user is refused, root above
// all. The name is written back into the config so that a restart by the daemon
// itself, long after the caller has gone, drops to the same user.
func authorizeProcessUser(caller Caller, cfg *config.ProcessConfig) error {
	// The spawn looks the name up exactly as stored, so store what was checked.
	cfg.User = strings.TrimSpace(cfg.User)

	if caller.IsRoot() {
		return nil
	}

	// An exec health check is a second command, and the daemon runs it itself,
	// as root, whatever user the process drops to. Until checks run under the
	// process's own credentials, only root may configure one.
	if cfg.HealthCheck != nil && strings.EqualFold(strings.TrimSpace(cfg.HealthCheck.Type), "exec") {
		return errors.New("exec health checks run as root and are only available to root; use an http or tcp check")
	}

	requested := cfg.User

	if requested == "" {
		name, err := lookupUsername(caller.UID)
		if err != nil {
			return fmt.Errorf("resolve calling user %d: %w", caller.UID, err)
		}

		cfg.User = name
		return nil
	}

	uid, err := lookupUID(requested)
	if err != nil {
		return fmt.Errorf("look up user %q: %w", requested, err)
	}

	if uid != caller.UID {
		return fmt.Errorf("user %q is not the calling user; only root may start a process as somebody else", requested)
	}

	return nil
}

// processNamePattern is what a process name may look like. The name becomes a
// directory under the log root and a key in the state store, so it must not be
// able to walk out of either. A colon is allowed because "name:instance"
// addresses one worker.
var processNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)

func validProcessName(name string) bool {
	return processNamePattern.MatchString(name) && !strings.Contains(name, "..")
}
