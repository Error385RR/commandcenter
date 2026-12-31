package gatewayapp

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"commandcenter/internal/gateway"
	"commandcenter/internal/local"
)

func Run(args []string) error {
	mode := "run"
	if len(args) > 0 && (args[0] == "run" || args[0] == "check" || args[0] == "bootstrap-admin") {
		mode, args = args[0], args[1:]
	}
	stateDefault := os.Getenv("STATE_DIRECTORY")
	if stateDefault == "" {
		stateDefault = "gateway-state"
	}
	fs := flag.NewFlagSet("ccctl gateway "+mode, flag.ContinueOnError)
	state := fs.String("state", stateDefault, "private gateway state directory")
	socket := fs.String("socket", local.DefaultSocket(), "coordinator Owner API Unix socket")
	listen := fs.String("listen", "127.0.0.1:8787", "HTTP listen address (loopback by default)")
	allowRemote := fs.Bool("allow-remote", false, "allow a non-loopback HTTP bind; use a TLS reverse proxy")
	origin := fs.String("origin", "http://localhost:8787", "exact browser origin allowed by the gateway")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected gateway argument %q", fs.Arg(0))
	}
	auth, err := gateway.NewAuth(gateway.FileStore{Path: filepath.Join(*state, "auth.json")})
	if err != nil {
		return err
	}
	switch mode {
	case "bootstrap-admin":
		token, err := auth.BootstrapAdmin()
		if err != nil {
			return err
		}
		fmt.Println("Gateway administrator credential (shown once):")
		fmt.Println(token)
		fmt.Println("Store it in a password manager; only its verifier is saved on disk.")
		return nil
	case "check":
		if !auth.HasPrincipals() {
			return errors.New("gateway administrator is not bootstrapped; run 'ccctl gateway bootstrap-admin'")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := gateway.CheckOwnerSocket(ctx, *socket); err != nil {
			return fmt.Errorf("Owner API check failed: %w", err)
		}
		fmt.Println("Gateway auth state is ready; Owner API socket is reachable.")
		return nil
	case "run":
		if err := ValidateListenAddress(*listen, *allowRemote); err != nil {
			return err
		}
		if !auth.HasPrincipals() {
			return errors.New("gateway administrator is not bootstrapped; run 'ccctl gateway bootstrap-admin'")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := gateway.CheckOwnerSocket(ctx, *socket)
		cancel()
		if err != nil {
			return fmt.Errorf("Owner API check failed: %w", err)
		}
		app := gateway.NewSocketApplication(auth, *socket)
		server, err := gateway.NewWebServer(app, *listen, *origin)
		if err != nil {
			return err
		}
		serverErr := make(chan error, 1)
		go func() {
			log.Printf("gateway listening on %s (allowed origin %s)", *listen, *origin)
			serverErr <- server.ListenAndServe()
		}()
		signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		select {
		case err := <-serverErr:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
		case <-signalCtx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdownCtx); err != nil {
				return err
			}
		}
		log.Print("gateway stopped")
		return nil
	default:
		return errors.New("gateway command must be run, check, or bootstrap-admin")
	}
}

func ValidateListenAddress(address string, allowRemote bool) error {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return fmt.Errorf("invalid gateway listen address: %w", err)
	}
	if !isLoopbackAddress(address) && !allowRemote {
		return errors.New("gateway must listen on loopback unless -allow-remote is set; use a TLS reverse proxy for remote access")
	}
	return nil
}

func isLoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
