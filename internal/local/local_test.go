package local

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Owner API transport uses Unix-domain sockets")
	}
	path := filepath.Join(t.TempDir(), "s")
	l, err := Listen(path, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	res, err := Client(path).Get("http://commandcenter/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if _, err := Listen(path, 0o600); err == nil {
		t.Fatal("took over a live socket")
	}
}
