// Package discovery finds the coordinator's IP on the local network. Replies are
// only hints: the caller must still verify the coordinator's certificate.
package discovery

import (
	"context"
	"net"
	"strconv"
	"time"
)

// DefaultPort is used for agent TLS (TCP) and discovery (UDP). IANA listed its
// range as unassigned when it was chosen.
const DefaultPort = 27465

const query, answer = "commandcenter? ", "commandcenter! "

// Serve answers queries for this CA until conn is closed.
func Serve(conn net.PacketConn, caFingerprint string) error {
	buf := make([]byte, 256)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		if string(buf[:n]) == query+caFingerprint {
			conn.WriteTo([]byte(answer+caFingerprint), from)
		}
	}
}

// Targets lists loopback and the broadcast address of every active IPv4 network.
func Targets() []net.IP {
	out := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv4bcast}
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && len(n.Mask) >= 4 {
				ip, mask := n.IP.To4(), n.Mask[len(n.Mask)-4:]
				out = append(out, net.IPv4(ip[0]|^mask[0], ip[1]|^mask[1], ip[2]|^mask[2], ip[3]|^mask[3]))
			}
		}
	}
	return out
}

// Find returns the host:port of each coordinator that answers before ctx ends
// or one second passes.
func Find(ctx context.Context, targets []net.IP, port int, caFingerprint string) ([]string, error) {
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetDeadline(deadline)
	for _, ip := range targets {
		conn.WriteToUDP([]byte(query+caFingerprint), &net.UDPAddr{IP: ip, Port: port}) // some targets may be unreachable
	}
	var found []string
	seen := map[string]bool{}
	buf := make([]byte, 256)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return found, nil // deadline reached
		}
		addr := net.JoinHostPort(from.IP.String(), strconv.Itoa(port))
		if string(buf[:n]) == answer+caFingerprint && !seen[addr] {
			seen[addr] = true
			found = append(found, addr)
		}
	}
}
