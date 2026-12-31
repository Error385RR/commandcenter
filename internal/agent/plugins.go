package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"commandcenter/internal/capability"
)

// pluginFile is a manifest in a plugin folder.
type pluginFile struct {
	capability.Manifest
	Program     string   `json:"program"`               // a file in the same folder
	Interpreter []string `json:"interpreter,omitempty"` // fixed words placed before it
}

// safe refuses anything other users could rewrite. Windows permissions are not
// visible here, so there the owner must protect the folder.
func safe(path string, wantDir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if wantDir != info.IsDir() || (!wantDir && !info.Mode().IsRegular()) {
		return fmt.Errorf("%s: not a regular file or folder", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&fs.FileMode(0o022) != 0 {
		return fmt.Errorf("%s: writable by group or others", path)
	}
	return nil
}

func digest(program string, interpreter []string) (string, error) {
	data, err := os.ReadFile(program)
	if err != nil {
		return "", err
	}
	words, err := json.Marshal(interpreter)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append(append(words, 0), data...))
	return hex.EncodeToString(sum[:]), nil
}

// limited keeps the first outputLimit bytes and discards the rest.
type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := outputLimit + 1 - l.Len(); room > 0 {
		l.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// LoadPlugins declares every plugin in dir. Each plugin can live in its own
// subdirectory containing manifest.json and its program. Legacy *.json
// manifests directly in dir are also supported. Options reach a plugin as a
// JSON object on standard input, never as arguments or through a shell.
func (a *Agent) LoadPlugins(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := safe(dir, true); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())

		if entry.IsDir() {
			if err := safe(path, true); err != nil {
				return fmt.Errorf("plugin %s: %w", entry.Name(), err)
			}
			manifest := filepath.Join(path, "manifest.json")
			if err := a.loadPlugin(path, manifest); err != nil {
				return fmt.Errorf("plugin %s: %w", entry.Name(), err)
			}
			continue
		}

		// Preserve compatibility with the original flat plugins/*.json layout.
		if !entry.Type().IsRegular() && !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if strings.HasSuffix(entry.Name(), ".json") {
			if err := a.loadPlugin(dir, path); err != nil {
				return fmt.Errorf("plugin %s: %w", entry.Name(), err)
			}
		}
	}
	return nil
}

func (a *Agent) loadPlugin(dir, file string) error {
	if err := safe(dir, true); err != nil {
		return err
	}
	if err := safe(file, false); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var p pluginFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return err
	}
	if p.Program == "" || p.Program != filepath.Base(p.Program) {
		return errors.New("program must be a file name in the plugin folder")
	}
	program := filepath.Join(dir, p.Program)
	if err := safe(program, false); err != nil {
		return err
	}
	if p.Digest, err = digest(program, p.Interpreter); err != nil {
		return err
	}
	if err := capability.ValidateManifests([]capability.Manifest{p.Manifest}); err != nil {
		return err
	}
	if _, exists := a.Capabilities[p.Name]; exists {
		return fmt.Errorf("%s is already declared", p.Name)
	}
	a.Declare(Capability{p.Manifest, func(ctx context.Context, opts map[string]string) (string, error) {
		if err := p.Check(opts); err != nil {
			return "", err
		}
		// The owner granted this exact program.
		if now, err := digest(program, p.Interpreter); err != nil || now != p.Digest {
			return "", errors.New("plugin changed since the agent started; restart it and grant again")
		}
		argv := append(append([]string{}, p.Interpreter...), program)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		input, err := json.Marshal(opts)
		if err != nil {
			return "", err
		}
		var out, errOut limited
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &out, &errOut
		cmd.Dir, cmd.WaitDelay = dir, 5*time.Second
		if err := cmd.Run(); err != nil {
			detail := strings.TrimSpace(errOut.String())
			return out.String(), fmt.Errorf("plugin failed: %w: %s", err, detail[:min(len(detail), 500)])
		}
		return out.String(), nil
	}})
	return nil
}
