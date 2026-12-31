package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"commandcenter/internal/protocol"
)

// Entry without a Result means execution started and its outcome is unknown.
type Entry struct {
	StartedAt time.Time
	Result    *protocol.CommandResult
}

// Journal keeps one file per command so repeats are recognised after a restart.
type Journal struct{ Dir string }

// path rejects IDs that are not UUIDs, so a command ID cannot escape Dir.
func (j Journal) path(id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", err
	}
	return filepath.Join(j.Dir, id+".json"), nil
}

func (j Journal) Load(id string) (Entry, bool, error) {
	var e Entry
	path, err := j.path(id)
	if err != nil {
		return e, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return e, false, nil
	}
	if err != nil {
		return e, false, err
	}
	return e, true, json.Unmarshal(data, &e)
}

// Save replaces an entry atomically.
func (j Journal) Save(id string, e Entry) error {
	path, err := j.path(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(j.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(j.Dir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Prune removes entries older than age. The coordinator stops redelivering long
// before that, so a removed command cannot run again.
func (j Journal) Prune(age time.Duration) error {
	entries, err := os.ReadDir(j.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && !e.IsDir() && time.Since(info.ModTime()) > age {
			errs = append(errs, os.Remove(filepath.Join(j.Dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}
