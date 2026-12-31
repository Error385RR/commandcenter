package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o755)
	script := filepath.Join(dir, "echo.sh")
	os.WriteFile(script, []byte("#!/bin/sh\ncat\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "echo.json"), []byte(`{"name":"test.echo","version":1,"description":"Echo",
		"risk":"read","options":[{"name":"text","required":true}],"program":"echo.sh"}`), 0o644)
	a := New("", "d1", "pc", t.TempDir())
	if err := a.LoadPlugins(dir); err != nil {
		t.Fatal(err)
	}
	c := a.Capabilities["test.echo"]
	out, err := c.Run(context.Background(), map[string]string{"text": "$(id); hi"})
	if err != nil || !strings.Contains(out, `"$(id); hi"`) {
		t.Fatal(out, err) // input must arrive as data, not be executed
	}
	os.WriteFile(script, []byte("#!/bin/sh\necho changed\n"), 0o755)
	if _, err := c.Run(context.Background(), map[string]string{"text": "x"}); err == nil {
		t.Fatal("ran a changed program")
	}
	b := New("", "d1", "pc", t.TempDir())
	if err := b.LoadPlugins(dir); err != nil || b.Capabilities["test.echo"].Hash() == c.Hash() {
		t.Fatal("a changed program must change the definition", err)
	}
	os.Chmod(script, 0o777)
	if New("", "d1", "pc", t.TempDir()).LoadPlugins(dir) == nil {
		t.Fatal("loaded a world-writable program")
	}
}
