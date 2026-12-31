// Package probe asks a program in the same container whether it is ready, for
// the health check of an image, which holds no shell and no HTTP client (spec
// 016, Start order and health checks).
package probe

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// timeout is how long the program may take to answer.
var timeout = 2 * time.Second

// Ready asks for /ready at the address on which the program listens, such as
// :8081. It returns nil only for an answer 200.
func Ready(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	address := net.JoinHostPort(host, port)
	// The client dials the address itself. A URL takes no zone of an IPv6
	// address, and a proxy of the environment has no say here.
	client := &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, address)
		},
	}}
	r, err := client.Get("http://localhost/ready")
	if err != nil {
		return fmt.Errorf("%s: %w", address, err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("/ready answers %s", r.Status)
	}
	return nil
}
