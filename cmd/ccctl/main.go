// Command ccctl runs and manages CommandCenter services.
//
//	sudo ccctl install coordinator
//	sudo ccctl install agent -join STRING -id NAME [-root DIR] [-url URL]
//	ccctl start|stop|status|restart|logs|uninstall coordinator|agent|gateway
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"commandcenter/internal/agentapp"
	"commandcenter/internal/cli"
	"commandcenter/internal/coordinatorapp"
	"commandcenter/internal/gatewayapp"
	"commandcenter/internal/local"
	servicemgr "commandcenter/internal/service"
	"commandcenter/internal/tui"
)

type serviceConfig struct {
	user, unit, state, role string
}

const ccctlPath = "/usr/local/bin/ccctl"

var services = map[string]serviceConfig{
	"coordinator": {"commandcenter", "commandcenter-coordinator.service", "commandcenter", "coordinator"},
	"agent":       {"ccagent", "commandcenter-agent.service", "commandcenter-agent", "agent"},
	"gateway":     {"ccgateway", "commandcenter-gateway.service", "commandcenter-gateway", "gateway"},
}

func spec(role, root, plugins string, serviceArgs ...string) servicemgr.Spec {
	s := services[role]
	state := defaultStateDir(s)
	binary := ccctlPath
	if runtime.GOOS == "windows" {
		binary, _ = os.Executable()
	}
	command := []string{binary, role}
	if role == "agent" {
		if len(serviceArgs) > 0 && serviceArgs[0] != "" {
			state = serviceArgs[0]
		}
		command = append(command, "-state", state)
		if root != "" {
			command = append(command, "-root", root)
		}
		if plugins != "" {
			command = append(command, "-plugins", plugins)
		}
		if len(serviceArgs) > 1 && serviceArgs[1] != "" {
			command = append(command, "-url", serviceArgs[1])
		}
	} else if role == "gateway" {
		if len(serviceArgs) >= 4 {
			state = serviceArgs[0]
		}
		command = append(command, "run", "-state", state)
		if len(serviceArgs) >= 4 {
			command = append(command, "-socket", serviceArgs[1], "-listen", serviceArgs[2], "-origin", serviceArgs[3])
			if len(serviceArgs) >= 5 && serviceArgs[4] == "true" {
				command = append(command, "-allow-remote")
			}
		} else {
			command = append(command, "-socket", local.DefaultSocket(), "-listen", "127.0.0.1:8787", "-origin", "http://localhost:8787")
		}
	}
	return servicemgr.Spec{
		Name: s.roleServiceName(), Description: "CommandCenter " + role,
		User: s.user, Group: s.user, StateDir: state,
		RunDir: "/run/commandcenter", LogDir: path.Join("/var/log/commandcenter", role),
		Command: command, Coordinator: role == "coordinator",
		SupplementaryGroups: func() []string {
			socket := local.DefaultSocket()
			if len(serviceArgs) >= 2 {
				socket = serviceArgs[1]
			}
			if role == "gateway" && socket == local.SystemSocket {
				return []string{"commandcenter"}
			}
			return nil
		}(),
	}
}

func defaultStateDir(s serviceConfig) string {
	if runtime.GOOS == "windows" {
		base := os.Getenv("ProgramData")
		if base == "" {
			base = `C:\ProgramData`
		}
		return filepath.Join(base, "CommandCenter", s.state)
	}
	return path.Join("/var/lib", s.state)
}

func (s serviceConfig) roleServiceName() string { return strings.TrimSuffix(s.unit, ".service") }

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// copySelf atomically installs the unified executable.
func copySelf(dest string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dest), ".cc-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Chmod(0o755), out.Close()); err != nil {
		return err
	}
	return os.Rename(out.Name(), dest)
}

func install(role string, args []string) error {
	fs := flag.NewFlagSet("install "+role, flag.ExitOnError)
	join := fs.String("join", "", "join string (agent)")
	id := fs.String("id", "", "device ID (agent)")
	autoEnroll := fs.Bool("auto-enroll", false, "request approval automatically using -ca (agent)")
	caFingerprint := fs.String("ca", "", "trusted coordinator CA fingerprint (agent automatic enrollment)")
	root := fs.String("root", "", "folder for file search (agent)")
	plugins := fs.String("plugins", "", "plugin folder (agent)")
	url := fs.String("url", "", "coordinator URL if discovery fails (agent)")
	stateDir := fs.String("state", defaultStateDir(services[role]), "persistent service state directory")
	socket := fs.String("socket", local.DefaultSocket(), "Owner API socket (gateway)")
	listen := fs.String("listen", "127.0.0.1:8787", "gateway HTTP listen address")
	origin := fs.String("origin", "http://localhost:8787", "exact allowed browser origin for gateway")
	allowRemote := fs.Bool("allow-remote", false, "allow gateway to bind beyond loopback; use a TLS reverse proxy")
	fs.Parse(args)
	s := services[role]
	if *autoEnroll && (*join != "" || role != "agent") {
		return errors.New("-auto-enroll is supported for agents and cannot be combined with -join")
	}
	if *autoEnroll && *caFingerprint == "" {
		return errors.New("-ca is required with -auto-enroll")
	}
	if *allowRemote && role != "gateway" {
		return errors.New("-allow-remote is only valid for the gateway")
	}
	if role == "gateway" {
		if err := gatewayapp.ValidateListenAddress(*listen, *allowRemote); err != nil {
			return err
		}
	}
	if role == "gateway" {
		cleanState := path.Clean(*stateDir)
		if !path.IsAbs(cleanState) || !strings.HasPrefix(cleanState, "/var/lib/") {
			return errors.New("gateway service state must be an absolute path under /var/lib")
		}
		*stateDir = cleanState
	}
	mgr, err := servicemgr.Detect()
	if err != nil {
		return err
	}
	if mgr.Name() == "windows" {
		if role != "agent" {
			return errors.New("Windows service installation currently supports the agent role")
		}
		if err := servicemgr.CheckWindowsServiceManagerAccess(); err != nil {
			return err
		}
		state, err := filepath.Abs(*stateDir)
		if err != nil {
			return err
		}
		programData := os.Getenv("ProgramData")
		if programData == "" {
			programData = `C:\ProgramData`
		}
		stateRoot, err := filepath.Abs(filepath.Join(programData, "CommandCenter"))
		if err != nil {
			return err
		}
		relativeState, err := filepath.Rel(stateRoot, state)
		if err != nil || relativeState == ".." || strings.HasPrefix(relativeState, ".."+string(filepath.Separator)) {
			return fmt.Errorf("Windows agent state must be inside %s", stateRoot)
		}
		if err := os.MkdirAll(state, 0o700); err != nil {
			return err
		}
		if err := servicemgr.PrepareWindowsState(state); err != nil {
			return err
		}
		if *join != "" || *autoEnroll {
			if *id == "" {
				return errors.New("-id is required with -join or -auto-enroll")
			}
			binary, err := os.Executable()
			if err != nil {
				return err
			}
			cmd := []string{"agent", "-pair-only", "-state", state}
			if *autoEnroll {
				cmd = append(cmd, "-auto-enroll", "-ca", *caFingerprint, "-id", *id)
			} else {
				cmd = append(cmd, "-join", *join, "-id", *id)
			}
			if *url != "" {
				cmd = append(cmd, "-url", *url)
			}
			pair := exec.Command(binary, cmd...)
			pair.Stdin, pair.Stdout, pair.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := pair.Run(); err != nil {
				return fmt.Errorf("agent pairing failed: %w", err)
			}
		} else if _, err := os.Stat(filepath.Join(state, "device.crt")); err != nil {
			return errors.New("not paired yet: pass -join and -id")
		}
		if *root != "" {
			if err := os.MkdirAll(*root, 0o755); err != nil {
				return fmt.Errorf("create shared folder: %w", err)
			}
		}
		if *plugins != "" {
			if info, err := os.Stat(*plugins); err != nil || !info.IsDir() {
				return fmt.Errorf("plugin folder must exist and be a directory: %s", *plugins)
			}
		}
		return mgr.Install(spec(role, *root, *plugins, state, *url))
	}

	if *plugins != "" {
		abs, err := filepath.Abs(*plugins)
		if err != nil {
			return err
		}
		*plugins = abs
	}
	if *root != "" {
		abs, err := filepath.Abs(*root)
		if err != nil {
			return err
		}
		*root = abs
	}
	if err := exec.Command("id", s.user).Run(); err != nil {
		if err := run("useradd", "--system", "--user-group", "--no-create-home", "--shell", "/usr/sbin/nologin", s.user); err != nil {
			return err
		}
	}
	if err := copySelf(ccctlPath); err != nil {
		return err
	}
	if role == "gateway" && *socket == local.SystemSocket {
		if err := exec.Command("getent", "group", "commandcenter").Run(); err != nil {
			return errors.New("the coordinator service group is required for the gateway to access its Owner API socket")
		}
		if err := run("usermod", "-a", "-G", "commandcenter", s.user); err != nil {
			return fmt.Errorf("grant gateway access to the Owner API socket: %w", err)
		}
	}
	if role != "coordinator" {
		state := *stateDir
		if err := run("install", "-d", "-m", "0700", "-o", s.user, "-g", s.user, state); err != nil {
			return err
		}
		if role == "agent" && (*join != "" || *autoEnroll) {
			if *id == "" {
				return errors.New("-id is required with -join or -auto-enroll")
			}
			// Pair as the service user so it owns its key.
			cmd := []string{"-u", s.user, "--", ccctlPath, "agent", "-pair-only", "-state", state}
			if *autoEnroll {
				cmd = append(cmd, "-auto-enroll", "-ca", *caFingerprint, "-id", *id)
			} else {
				cmd = append(cmd, "-join", *join, "-id", *id)
			}
			if *url != "" {
				cmd = append(cmd, "-url", *url)
			}
			if err := run("runuser", cmd...); err != nil {
				return fmt.Errorf("pairing failed: %w", err)
			}
		} else if role == "agent" {
			if _, err := os.Stat(filepath.Join(state, "device.crt")); err != nil {
				return errors.New("not paired yet: pass -join and -id")
			}
		} else if role == "gateway" {
			// The gateway state contains only its local auth verifier. Keep it
			// readable by the dedicated service account after an interactive bootstrap.
			if _, err := os.Stat(filepath.Join(state, "auth.json")); err == nil {
				if err := run("chown", s.user+":"+s.user, filepath.Join(state, "auth.json")); err != nil {
					return err
				}
			} else {
				cmd := []string{"-u", s.user, "--", ccctlPath, "gateway", "bootstrap-admin", "-state", state}
				if err := run("runuser", cmd...); err != nil {
					return fmt.Errorf("gateway bootstrap failed: %w", err)
				}
			}
		}
	}
	if role == "gateway" {
		return mgr.Install(spec(role, *root, *plugins, *stateDir, *socket, *listen, *origin, fmt.Sprint(*allowRemote)))
	}
	if role == "agent" {
		return mgr.Install(spec(role, *root, *plugins, *stateDir, *url))
	}
	return mgr.Install(spec(role, *root, *plugins))
}

// uninstall keeps keys and data, so reinstalling does not break pairings.
func uninstall(role string) error {
	s := services[role]
	mgr, err := servicemgr.Detect()
	if err != nil {
		return err
	}
	if err := mgr.Uninstall(s.roleServiceName()); err != nil {
		return err
	}
	if mgr.Name() == "windows" {
		fmt.Println("service data is kept in its configured state directory")
		return nil
	}
	shared := false
	for otherRole, other := range services {
		if otherRole == role {
			continue
		}
		path := filepath.Join("/etc/systemd/system", other.unit)
		if mgr.Name() == "runit" {
			path = filepath.Join("/etc/sv", other.roleServiceName())
		}
		if _, err := os.Stat(path); err == nil {
			shared = true
		}
	}
	if !shared {
		if err := os.Remove(ccctlPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	fmt.Println("service data is kept in its configured state directory")
	return nil
}

func main() {
	log.SetFlags(0)
	if err := dispatch(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func dispatch(args []string) error {
	if len(args) == 0 {
		cli.Run(nil)
		return nil
	}
	mode := args[0]
	if mode == "help" || mode == "--help" || mode == "-h" {
		fmt.Println("usage: ccctl [coordinator|agent|gateway|tui|install|start|stop|status|restart|logs|uninstall|service-manager] [arguments]")
		fmt.Println("       ccctl [owner command ...]")
		return nil
	}
	switch mode {
	case "coordinator":
		coordinatorapp.Run(args[1:])
		return nil
	case "agent":
		if servicemgr.IsWindowsService() {
			return servicemgr.RunWindowsService(services["agent"].roleServiceName(), func(ctx context.Context) error {
				return agentapp.RunContext(args[1:], ctx)
			})
		}
		return agentapp.Run(args[1:])
	case "gateway":
		return gatewayapp.Run(args[1:])
	case "cli":
		cli.Run(args[1:])
		return nil
	case "tui":
		fs := flag.NewFlagSet("ccctl tui", flag.ContinueOnError)
		socket := fs.String("socket", local.DefaultSocket(), "coordinator Owner API Unix socket")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("unexpected TUI argument %q", fs.Arg(0))
		}
		return tui.Run(*socket)
	case "install", "start", "stop", "status", "restart", "logs", "uninstall":
		return manage(args)
	case "service-manager":
		mgr, err := servicemgr.Detect()
		if err != nil {
			return err
		}
		fmt.Println(mgr.Name())
		return nil
	default:
		cli.Run(args)
		return nil
	}
}

func manage(args []string) error {
	if len(args) < 2 || services[args[1]].unit == "" {
		return errors.New("usage: ccctl install|start|stop|status|restart|logs|uninstall coordinator|agent|gateway [flags]")
	}
	action, role := args[0], args[1]
	mgr, err := servicemgr.Detect()
	if err != nil {
		return err
	}
	if mgr.Name() == "windows" && role != "agent" {
		return errors.New("Windows service management currently supports the agent role only")
	}
	switch action {
	case "install":
		err = install(role, args[2:])
	case "uninstall":
		err = uninstall(role)
	case "status":
		err = mgr.Status(services[role].roleServiceName())
	case "start":
		err = mgr.Start(services[role].roleServiceName())
	case "stop":
		err = mgr.Stop(services[role].roleServiceName())
	case "restart":
		err = mgr.Restart(services[role].roleServiceName())
	case "logs":
		err = mgr.Logs(services[role].roleServiceName())
	default:
		return errors.New("unknown action: " + action)
	}
	return err
}
