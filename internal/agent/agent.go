// Package agent polls the coordinator and runs the commands it is given.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"commandcenter/internal/api"
	"commandcenter/internal/capability"
	"commandcenter/internal/protocol"
)

type Handler func(context.Context, map[string]string) (string, error)

type Agent struct {
	BaseURL, DeviceID, Name string
	Capabilities            map[string]Capability
	Client                  *http.Client
	Journal                 Journal
	fileRoots               []*os.Root
	Heartbeat               time.Duration // interval while a command runs
	// Locate, if set, is asked for a new address when the coordinator is unreachable.
	Locate func(context.Context) (string, error)
}

// Close releases resources held by the agent's capabilities.
func (a *Agent) Close() error {
	var firstErr error
	for _, root := range a.fileRoots {
		if err := root.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	a.fileRoots = nil
	return firstErr
}

// New returns an agent that can only run read-only capabilities. Set Client to
// one carrying the device certificate, and call AllowFiles to enable search.
func New(baseURL, deviceID, name, journalDir string) *Agent {
	return &Agent{
		Journal: Journal{Dir: journalDir},
		BaseURL: baseURL, DeviceID: deviceID, Name: name,
		Capabilities: builtins(),
		Heartbeat:    time.Second,
		Client:       &http.Client{Timeout: 10 * time.Second},
	}
}

func systemStatus(context.Context, map[string]string) (string, error) {
	host, err := os.Hostname()
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("host=%s os=%s arch=%s cpus=%d", host, runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		if fields := strings.Fields(string(data)); len(fields) > 0 {
			out += " uptime_seconds=" + fields[0]
		}
	}
	return out, nil
}

// statusError is a refusal from the coordinator, as opposed to a network fault.
type statusError string

func (e statusError) Error() string { return string(e) }

func (a *Agent) call(ctx context.Context, method, path string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.BaseURL+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var reply api.Reply
		json.NewDecoder(res.Body).Decode(&reply)
		return res.StatusCode, statusError(fmt.Sprintf("%s: %s %s", path, res.Status, reply.Error))
	}
	if out != nil && res.StatusCode == http.StatusOK {
		return res.StatusCode, json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode, nil
}

func (a *Agent) Hello(ctx context.Context) error {
	manifests := make([]capability.Manifest, 0, len(a.Capabilities))
	for _, c := range a.Capabilities {
		manifests = append(manifests, c.Manifest)
	}
	slices.SortFunc(manifests, func(x, y capability.Manifest) int { return strings.Compare(x.Name, y.Name) })
	_, err := a.call(ctx, "POST", "/v1/agent/hello", api.Hello{DeviceID: a.DeviceID, Name: a.Name, OS: runtime.GOOS, Capabilities: manifests}, nil)
	return err
}

func (a *Agent) post(ctx context.Context, kind string, body any) error {
	_, err := a.call(ctx, "POST", "/v1/agent/"+kind, body, nil)
	return err
}

// Step handles at most one command.
func (a *Agent) Step(ctx context.Context) error {
	var req protocol.CommandRequest
	code, err := a.call(ctx, "GET", "/v1/agent/next", nil, &req)
	if err != nil || code != http.StatusOK {
		return err
	}
	entry, seen, err := a.Journal.Load(req.ID)
	if err != nil {
		return err
	}
	name := req.Domain + "." + req.Operation
	declared, ok := a.Capabilities[name]
	if !ok && !seen {
		return a.post(ctx, "response", protocol.CommandResponse{CommandID: req.ID, Error: "unsupported: " + name})
	}
	// Accept before journalling: a lost acceptance must not look like a crash.
	if err := a.post(ctx, "response", protocol.CommandResponse{CommandID: req.ID, Accepted: true}); err != nil {
		return err
	}
	if seen {
		return a.replay(ctx, req.ID, entry)
	}
	result := protocol.CommandResult{CommandID: req.ID, StartedAt: time.Now()}
	if err := a.Journal.Save(req.ID, Entry{StartedAt: result.StartedAt}); err != nil {
		return err
	}
	result.Output, err = a.execute(ctx, declared, req.Options)
	if err != nil {
		result.Error = err.Error()
	}
	result.FinishedAt = time.Now()
	if err := a.Journal.Save(req.ID, Entry{StartedAt: result.StartedAt, Result: &result}); err != nil {
		return err
	}
	return a.post(ctx, "result", result)
}

const (
	runLimit    = 5 * time.Minute
	outputLimit = 256 << 10
)

// execute runs a capability while heartbeats continue, so a slow command does
// not make the device look offline.
func (a *Agent) execute(ctx context.Context, c Capability, opts map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(a.Heartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				a.Hello(ctx) // failures are retried by the next tick or by Run
			}
		}
	}()
	out, err := c.Run(ctx, opts)
	close(stop)
	<-done
	if len(out) > outputLimit {
		out = strings.ToValidUTF8(out[:outputLimit], "") + "\n(truncated)"
	}
	return out, err
}

// replay answers a repeated delivery without running the command again.
func (a *Agent) replay(ctx context.Context, id string, entry Entry) error {
	if entry.Result == nil {
		entry.Result = &protocol.CommandResult{
			CommandID: id, Unknown: true,
			Error:     "agent stopped before recording the outcome",
			StartedAt: entry.StartedAt, FinishedAt: time.Now(),
		}
		if err := a.Journal.Save(id, entry); err != nil {
			return err
		}
	}
	return a.post(ctx, "result", *entry.Result)
}

// Run sends heartbeats and polls until ctx is cancelled.
func (a *Agent) Run(ctx context.Context, every time.Duration, logf func(string, ...any)) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		err := a.Hello(ctx)
		var refused statusError
		if err != nil && a.Locate != nil && !errors.As(err, &refused) {
			if url, findErr := a.Locate(ctx); findErr == nil {
				a.BaseURL = url
			}
		}
		if err == nil {
			err = a.Step(ctx)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			logf("agent: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
