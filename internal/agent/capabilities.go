package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"commandcenter/internal/capability"
)

const maxLines = 200

// Capability is declared once: what it is, and the code that runs it.
type Capability struct {
	capability.Manifest
	Run Handler
}

// Declare adds or replaces a capability.
func (a *Agent) Declare(c Capability) { a.Capabilities[c.Name] = c }

func builtins() map[string]Capability {
	out := map[string]Capability{}
	for _, c := range []Capability{
		{capability.Manifest{Name: "system.status", Version: 1, Risk: capability.Read,
			Description: "Read basic system information"}, systemStatus},
		{capability.Manifest{Name: "process.list", Version: 1, Risk: capability.Read,
			Description: "List process IDs and names"}, processList},
	} {
		out[c.Name] = c
	}
	// Elsewhere, process.list can be supplied as a plugin.
	if runtime.GOOS != "linux" {
		delete(out, "process.list")
	}
	return out
}

// processList reports names only; command lines often contain secrets.
func processList(ctx context.Context, _ map[string]string) (string, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", errors.New("process listing needs /proc (Linux)")
	}
	var lines []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		name, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue // the process has exited
		}
		lines = append(lines, e.Name()+" "+strings.TrimSpace(string(name)))
		if len(lines) == maxLines {
			lines = append(lines, "(truncated)")
			break
		}
	}
	return strings.Join(lines, "\n"), ctx.Err()
}

// AllowFiles enables files.search inside root. os.Root stops "..", absolute
// paths and symlinks from reaching outside it.
func (a *Agent) AllowFiles(root string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	a.fileRoots = append(a.fileRoots, r)
	a.Declare(Capability{
		capability.Manifest{Name: "files.search", Version: 1, Risk: capability.Read,
			Description: "Find files inside the shared folder",
			Options:     []capability.Option{{Name: "path", Required: true}, {Name: "name"}}},
		func(ctx context.Context, opts map[string]string) (string, error) {
			return search(ctx, r.FS(), opts["path"], opts["name"])
		},
	})
	return nil
}

// search lists files under dir whose name contains part, ignoring case.
func search(ctx context.Context, fsys fs.FS, dir, part string) (string, error) {
	var found []string
	visited := 0
	err := fs.WalkDir(fsys, dir, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if path == dir {
				return err
			}
			return nil // skip unreadable entries
		}
		if visited++; visited > 20000 || len(found) == maxLines {
			found = append(found, "(truncated)")
			return fs.SkipAll
		}
		if !d.IsDir() && strings.Contains(strings.ToLower(d.Name()), strings.ToLower(part)) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("search %q: %w", dir, err)
	}
	return strings.Join(found, "\n"), nil
}
