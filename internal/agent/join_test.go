package agent

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"commandcenter/internal/discovery"
)

func TestJoinString(t *testing.T) {
	ca := strings.Repeat("a", 64)
	cfg, token, err := ParseJoin(JoinString(ca, "tok", 27465))
	if err != nil || token != "tok" || cfg.CA != ca || cfg.Port != 27465 {
		t.Fatal(cfg, token, err)
	}
	if _, _, err := ParseJoin("rubbish"); err == nil {
		t.Fatal("accepted")
	}
}

func TestDiscoveryVerifiesCoordinator(t *testing.T) {
	e := setup(t)
	_, portText, _ := net.SplitHostPort(e.agents.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	udp, err := net.ListenPacket("udp4", "127.0.0.1:"+portText)
	if err != nil {
		t.Skip("UDP port busy:", err)
	}
	defer udp.Close()
	go discovery.Serve(udp, e.ca.Fingerprint())
	url, err := Config{CA: e.ca.Fingerprint(), Port: port}.Locate(context.Background())
	if err != nil || !strings.HasSuffix(url, ":"+portText) {
		t.Fatal(url, err)
	}
	if _, err := (Config{CA: strings.Repeat("0", 64), Port: port}).Locate(context.Background()); err == nil {
		t.Fatal("found a coordinator with the wrong CA")
	}
}

func TestWaitKeepsTrying(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	tries := 0
	// Nothing answers for this CA, so only the context ends the wait.
	_, err := Config{CA: strings.Repeat("0", 64), Port: 9}.Wait(ctx, time.Millisecond, func(string, ...any) { tries++ })
	if err != context.DeadlineExceeded || tries == 0 {
		t.Fatal(err, tries)
	}
}
