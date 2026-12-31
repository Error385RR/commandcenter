// Command agent runs on a managed device.
//
//	agent -join <string> -id laptop   # once
//	agent                             # afterwards
package agentapp

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"commandcenter/internal/agent"
	"commandcenter/internal/discovery"
)

func Run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := RunContext(args, ctx)
	if errors.Is(err, flag.ErrHelp) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// RunContext runs the agent under a caller-owned lifetime, including a service manager's stop request.
func RunContext(args []string, ctx context.Context) error {
	fs := flag.NewFlagSet("ccctl agent", flag.ContinueOnError)
	join := fs.String("join", "", "join string from 'cc admin token'; pairs this device")
	id := fs.String("id", "laptop", "device ID, used when pairing")
	url := fs.String("url", "", "coordinator URL, for networks where discovery fails (e.g. a VPN)")
	port := fs.Int("port", 0, "change the coordinator's port")
	dir := fs.String("state", "agent-state", "directory for the config, key, certificate and journal")
	root := fs.String("root", "", "folder files.search may read; empty disables it")
	pairOnly := fs.Bool("pair-only", false, "pair, then exit (used by the installer)")
	plugins := fs.String("plugins", "", "folder of plugins; only trusted users may write to it")
	autoEnroll := fs.Bool("auto-enroll", false, "request coordinator approval using a trusted CA fingerprint")
	caFingerprint := fs.String("ca", "", "trusted coordinator CA fingerprint for automatic enrollment")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument: %s", fs.Arg(0))
	}
	if *autoEnroll && *join != "" {
		return errors.New("-auto-enroll cannot be combined with -join")
	}

	var cfg agent.Config
	var token string
	var err error
	if *join != "" {
		cfg, token, err = agent.ParseJoin(*join)
	} else if *autoEnroll {
		decoded, decodeErr := hex.DecodeString(*caFingerprint)
		if decodeErr != nil || len(decoded) != 32 {
			return errors.New("-auto-enroll requires -ca with a 64-character SHA-256 fingerprint")
		}
		port := *port
		if port == 0 {
			port = discovery.DefaultPort
		}
		cfg = agent.Config{CA: strings.ToLower(*caFingerprint), Port: port, URL: *url}
	} else {
		cfg, err = agent.LoadConfig(*dir)
	}
	if err != nil {
		return err
	}
	if *url != "" {
		cfg.URL = *url
	}
	if *port != 0 {
		cfg.Port = *port
	}
	server, err := cfg.Wait(ctx, 2*time.Second, log.Printf)
	if err != nil {
		return err
	}
	if token != "" {
		err := agent.Enroll(ctx, server, cfg.CA, token, *id, *dir, func(key string) {
			log.Printf("waiting for approval; on the coordinator run: cc admin approve %s %s", *id, key[:16])
		})
		if err != nil {
			return err
		}
		log.Print("paired")
	} else if *autoEnroll {
		if err := agent.EnrollPending(ctx, server, cfg.CA, *id, *dir, func(key string) {
			log.Printf("waiting for approval; on the coordinator run: cc admin approve %s %s", *id, key[:16])
		}); err != nil {
			return err
		}
		log.Print("enrollment approved and paired")
	}
	if err := cfg.Save(*dir); err != nil {
		return err
	}
	if *pairOnly {
		return nil
	}
	client, deviceID, err := agent.Credentials(server, cfg.CA, *dir)
	if err != nil {
		return err
	}
	name, err := os.Hostname()
	if err != nil {
		name = deviceID
	}
	a := agent.New(server, deviceID, name, *dir+"/journal")
	defer a.Close()
	if err := a.Journal.Prune(90 * 24 * time.Hour); err != nil {
		log.Printf("journal cleanup: %v", err)
	}
	a.Client, a.Locate = client, cfg.Locate
	if *root != "" {
		if err := a.AllowFiles(*root); err != nil {
			return err
		}
	}
	if *plugins != "" {
		if err := a.LoadPlugins(*plugins); err != nil {
			return err
		}
	}
	log.Printf("using coordinator at %s", server)
	return a.Run(ctx, time.Second, log.Printf)
}
