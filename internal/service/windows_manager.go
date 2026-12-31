//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

type Windows struct{}

var _ Manager = Windows{}

func windowsManager() (Manager, error) { return Windows{}, nil }
func (Windows) Name() string           { return "windows" }

func PrepareWindowsState(path string) error {
	cmd := exec.Command("icacls.exe", path, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-19:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("secure agent service state directory: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func IsWindowsService() bool { ok, _ := svc.IsWindowsService(); return ok }

func CheckWindowsServiceManagerAccess() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to Windows service manager (run elevated): %w", err)
	}
	return m.Disconnect()
}

func (Windows) Install(s Spec) error {
	if s.Name == "" || len(s.Command) == 0 {
		return errors.New("Windows service name and command are required")
	}
	if s.StateDir != "" {
		if err := PrepareWindowsState(s.StateDir); err != nil {
			return err
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to Windows service manager (run elevated): %w", err)
	}
	defer m.Disconnect()

	if existing, err := m.OpenService(s.Name); err == nil {
		status, queryErr := existing.Query()
		if queryErr == nil && status.State != svc.Stopped {
			_, _ = existing.Control(svc.Stop)
			if err := waitServiceState(existing, svc.Stopped, 30*time.Second); err != nil {
				_ = existing.Close()
				return fmt.Errorf("stop existing service before reconfiguration: %w", err)
			}
		}
		if err := existing.Delete(); err != nil {
			_ = existing.Close()
			return fmt.Errorf("remove existing service configuration: %w", err)
		}
		_ = existing.Close()
		if err := waitServiceRemoved(m, s.Name, 10*time.Second); err != nil {
			return err
		}
	} else if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	if err := installWindowsExecutable(&s.Command[0]); err != nil {
		return err
	}

	if err := eventlog.Install(s.Name, s.Command[0], false, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil && !strings.Contains(err.Error(), "already exists") {
		return fmt.Errorf("register Windows event source: %w", err)
	}
	service, err := m.CreateService(s.Name, s.Command[0], mgr.Config{
		DisplayName:      s.Description,
		Description:      s.Description,
		StartType:        mgr.StartAutomatic,
		ErrorControl:     mgr.ErrorNormal,
		ServiceStartName: `NT AUTHORITY\LocalService`,
	}, s.Command[1:]...)
	if err != nil {
		return fmt.Errorf("create Windows service: %w", err)
	}
	defer service.Close()
	if err := service.Start(); err != nil {
		return fmt.Errorf("start installed Windows service: %w", err)
	}
	return nil
}

func installWindowsExecutable(path *string) error {
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	destination := filepath.Join(programFiles, "CommandCenter", "ccctl.exe")
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current, _ = filepath.Abs(current)
	destination, _ = filepath.Abs(destination)
	if strings.EqualFold(current, destination) {
		*path = destination
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return fmt.Errorf("create CommandCenter program directory: %w", err)
	}
	in, err := os.Open(current)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".ccctl-*.exe")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_, copyErr := io.Copy(tmp, in)
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return fmt.Errorf("copy ccctl into Program Files: %w", err)
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		return fmt.Errorf("install ccctl into Program Files: %w", err)
	}
	*path = destination
	return nil
}

func (Windows) Start(name string) error {
	service, err := openWindowsService(name)
	if err != nil {
		return err
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return err
	}
	if status.State == svc.Running {
		return nil
	}
	return service.Start()
}

func (Windows) Stop(name string) error {
	service, err := openWindowsService(name)
	if err != nil {
		return err
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return err
	}
	if status.State == svc.Stopped {
		return nil
	}
	if _, err := service.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	return waitServiceState(service, svc.Stopped, 30*time.Second)
}

func (w Windows) Restart(name string) error {
	if err := w.Stop(name); err != nil {
		return err
	}
	return w.Start(name)
}

func (Windows) Status(name string) error {
	service, err := openWindowsService(name)
	if err != nil {
		return err
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return err
	}
	fmt.Printf("%s: %s\n", name, serviceStateName(status.State))
	return nil
}

func (Windows) Logs(name string) error {
	query := "*" + "[System[Provider[@Name='" + name + "']]]"
	return command("wevtutil.exe", "qe", "Application", "/q:"+query, "/f:text", "/c:100", "/rd:true")
}

func (Windows) Uninstall(name string) error {
	if err := (Windows{}).Stop(name); err != nil && !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	service, err := m.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	defer service.Close()
	if err := service.Delete(); err != nil {
		return err
	}
	if err := eventlog.Remove(name); err != nil {
		return err
	}
	return nil
}

func openWindowsService(name string) (*mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, err
	}
	defer m.Disconnect()
	service, err := m.OpenService(name)
	if err != nil {
		return nil, err
	}
	// Service handles remain valid after disconnecting the manager connection.
	return service, nil
}

func waitServiceState(service *mgr.Service, state svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status, err := service.Query()
		if err != nil {
			return err
		}
		if status.State == state {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for service state %s", serviceStateName(state))
}

func waitServiceRemoved(m *mgr.Mgr, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		service, err := m.OpenService(name)
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		if err == nil {
			_ = service.Close()
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for service %s to be removed", name)
}

func serviceStateName(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "start pending"
	case svc.StopPending:
		return "stop pending"
	case svc.Running:
		return "running"
	case svc.Paused:
		return "paused"
	default:
		return fmt.Sprintf("state %d", state)
	}
}

type serviceLogWriter struct{ log *eventlog.Log }

func (w serviceLogWriter) Write(data []byte) (int, error) {
	message := strings.TrimSpace(string(data))
	if message != "" {
		if err := w.log.Info(1, message); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}

type serviceHandler struct{ run func(context.Context) error }

func (h serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	statuses <- svc.Status{State: svc.StartPending, WaitHint: 10_000}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	statuses <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("service worker exited: %v", err)
				return true, 1
			}
			statuses <- svc.Status{State: svc.Stopped}
			return false, 0
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				statuses <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				statuses <- svc.Status{State: svc.StopPending, WaitHint: 10_000}
				cancel()
				err := <-done
				statuses <- svc.Status{State: svc.Stopped}
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("service worker stopped with an error: %v", err)
					return true, 1
				}
				return false, 0
			}
		}
	}
}

func RunWindowsService(name string, run func(context.Context) error) error {
	if run == nil {
		return errors.New("Windows service runner is required")
	}
	logHandle, err := eventlog.Open(name)
	if err != nil {
		return err
	}
	defer logHandle.Close()
	log.SetOutput(serviceLogWriter{log: logHandle})
	return svc.Run(name, serviceHandler{run: run})
}
