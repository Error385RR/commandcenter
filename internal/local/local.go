// Package local is the owner's channel to the coordinator: a Unix socket, so
// file permissions decide who may use it and nothing is exposed on a port.
package local

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"time"
)

// SystemSocket is where the installed coordinator service listens.
const SystemSocket = "/run/commandcenter/owner.sock"

// DefaultSocket prefers the installed service and falls back to the current folder.
func DefaultSocket() string {
	if _, err := os.Stat("/run/commandcenter"); err == nil {
		return SystemSocket
	}
	return "owner.sock"
}

// Listen creates the socket, replacing one left behind by a crash.
func Listen(path string, mode fs.FileMode) (net.Listener, error) {
	if info, err := os.Lstat(path); err == nil {
		if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			conn.Close()
			return nil, errors.New("another coordinator is already using " + path)
		}
		if info.Mode()&fs.ModeSocket == 0 {
			return nil, errors.New(path + " exists and is not a socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, mode); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Client sends every request to the socket, whatever host the URL names.
func Client(path string) *http.Client {
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
}
