package render

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
)

// upstream is a backend as its URL in a Group names it. The schema has
// checked the form of the URL.
type upstream struct {
	// host is in lower case, an IP address in its short standard form
	// without brackets.
	host string
	port uint32
	ip   bool
	tls  bool
	// path is that of the URL, without "/" at its end.
	path string
}

func parseUpstream(url string) upstream {
	scheme, rest, _ := strings.Cut(url, "://")
	u := upstream{tls: scheme == "https"}
	u.port = u.defaultPort()
	host, path, _ := strings.Cut(rest, "/")
	if path = strings.TrimRight(path, "/"); path != "" {
		u.path = "/" + path
	}
	if i := strings.LastIndexByte(host, ':'); i > strings.LastIndexByte(host, ']') {
		port, _ := strconv.ParseUint(host[i+1:], 10, 16)
		u.port = uint32(port)
		host = host[:i]
	}
	u.host = strings.ToLower(strings.Trim(host, "[]"))
	if a, err := netip.ParseAddr(u.host); err == nil {
		// Envoy cannot connect to an IPv4 address in the form of IPv6.
		u.host, u.ip = a.Unmap().String(), true
	}
	return u
}

func (u upstream) defaultPort() uint32 {
	if u.tls {
		return 443
	}
	return 80
}

// parseRemote splits the URL of a host that Envoy calls itself into the host
// and the URL as Envoy gets it, with the host in its standard form and
// everything behind it as written.
func parseRemote(url string) (upstream, string) {
	scheme, rest, _ := strings.Cut(url, "://")
	end := strings.IndexAny(rest+"/", "/?")
	path := rest[end:]
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := parseUpstream(scheme + "://" + rest[:end])
	return u, scheme + "://" + u.hostHeader() + path
}

// remoteName returns the name of the cluster of such a host. The hash tells
// apart what the text before it does not: scheme, port and form of the host.
func (u upstream) remoteName() string {
	sum := sha256.Sum256([]byte(u.address()))
	return resourceName("remote", strings.NewReplacer(".", "-", ":", "-").Replace(u.host), hex.EncodeToString(sum[:6]))
}

// address returns scheme, host and port.
func (u upstream) address() string {
	scheme, host := "http", u.host
	if u.tls {
		scheme = "https"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host + ":" + strconv.FormatUint(uint64(u.port), 10)
}

// hostHeader returns the Host header for the backend, with the port only if
// it is not the default of the scheme.
func (u upstream) hostHeader() string {
	host := u.host
	if u.ip && strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if u.port != u.defaultPort() {
		host += ":" + strconv.FormatUint(uint64(u.port), 10)
	}
	return host
}
