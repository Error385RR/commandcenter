package coordinatorapp

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"commandcenter/internal/agent"
	"commandcenter/internal/api"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/discovery"
	"commandcenter/internal/identity"
	"commandcenter/internal/local"
	"commandcenter/internal/storage"
)

func Run(args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	flag.CommandLine = flag.NewFlagSet("ccctl coordinator", flag.ExitOnError)
	// Service managers set these for the installed service.
	stateDir, runDir := os.Getenv("STATE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY")
	socketPath, mode := local.DefaultSocket(), fs.FileMode(0o600)
	if runDir != "" {
		socketPath, mode = filepath.Join(runDir, "owner.sock"), 0o660
	}
	socket := flag.String("socket", socketPath, "Unix socket for the owner's CLI")
	port := flag.Int("port", discovery.DefaultPort, "port for agents (TCP) and discovery (UDP)")
	state := flag.String("ca-dir", filepath.Join(stateDir, "coordinator-ca"), "directory holding the certificate authority")
	dbPath := flag.String("db", filepath.Join(stateDir, "commandcenter.db"), "SQLite database file")
	offline := flag.String("offline", "reject", "offline policy: reject or queue")
	keep := flag.Duration("keep", 30*24*time.Hour, "how long finished commands are kept; 0 keeps them forever")
	flag.CommandLine.Parse(args)
	if flag.NArg() > 0 {
		log.Fatalf("unexpected argument %q; for owner commands use the CLI: commandcenter %s", flag.Arg(0), strings.Join(flag.Args(), " "))
	}
	policy := coordinator.OfflinePolicy(*offline)
	if policy != coordinator.RejectOffline && policy != coordinator.QueueOffline {
		log.Fatal("-offline must be reject or queue")
	}
	store, err := storage.OpenStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	c, err := coordinator.Open(store)
	if err != nil {
		log.Fatal(err)
	}
	c.Offline = policy
	prune := func() {
		if err := c.GiveUpStale(); err != nil {
			log.Print(err)
		}
		if *keep > 0 {
			if _, err := c.Prune(time.Now().Add(-*keep)); err != nil {
				log.Print(err)
			}
		}
	}
	prune()
	go func() {
		for range time.Tick(time.Hour) {
			prune()
		}
	}()
	// Backups hold the CA key, so they stay private inside the state folder.
	backup := func() (string, error) {
		dir := filepath.Join(filepath.Dir(*dbPath), "backups", time.Now().Format("20060102-150405"))
		if err := os.MkdirAll(filepath.Join(dir, "coordinator-ca"), 0o700); err != nil {
			return "", err
		}
		for _, name := range []string{"ca.crt", "ca.key"} {
			data, err := os.ReadFile(filepath.Join(*state, name))
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(dir, "coordinator-ca", name), data, 0o600); err != nil {
				return "", err
			}
		}
		file := filepath.Join(dir, "commandcenter.db")
		if err := store.Backup(file); err != nil {
			return "", err
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		return abs, os.Chmod(file, 0o600)
	}
	c.RequireGrants = true
	ca, err := identity.LoadOrCreateCA(*state)
	if err != nil {
		log.Fatal(err)
	}
	tlsConfig, err := ca.ServerConfig()
	if err != nil {
		log.Fatal(err)
	}
	agents := fmt.Sprintf(":%d", *port)
	udp, err := net.ListenPacket("udp4", agents)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		if err := discovery.Serve(udp, ca.Fingerprint()); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Fatal(err)
		}
	}()
	agentServer := &http.Server{Addr: agents, Handler: api.Agents(c), TLSConfig: tlsConfig, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	go func() {
		if err := agentServer.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	go func() {
		for range time.Tick(time.Second) {
			c.MarkStale(10 * time.Second)
			if err := c.ExpireDue(); err != nil {
				log.Print(err)
			}
		}
	}()
	listener, err := local.Listen(*socket, mode)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Handler: api.Admin(c, ca, func(token string) string { return agent.JoinString(ca.Fingerprint(), token, *port) }, backup), ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	log.Printf("owner API on %s, agents on %s, CA fingerprint %s", *socket, agents, ca.Fingerprint())
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		_ = agentServer.Shutdown(shutdownCtx)
		_ = udp.Close()
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
