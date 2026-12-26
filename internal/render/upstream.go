package render

import (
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
