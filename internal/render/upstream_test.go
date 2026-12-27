package render

import "testing"

func TestParseRemote(t *testing.T) {
	for _, c := range []struct{ url, name, uri string }{
		{"https://login.example.com/realms/x/certs", "remote---login-example-com---2521892eb843", "https://login.example.com/realms/x/certs"},
		{"https://Login.Example.com:443/a?p=b2c_1", "remote---login-example-com---2521892eb843", "https://login.example.com/a?p=b2c_1"},
		{"http://login.example.com", "remote---login-example-com---a719b1be7fd5", "http://login.example.com/"},
		{"http://login.example.com:80?p=/a", "remote---login-example-com---a719b1be7fd5", "http://login.example.com/?p=/a"},
		{"https://[2001:DB8::1]:8443/k//", "remote---2001-db8--1---c16a79af7d62", "https://[2001:db8::1]:8443/k//"},
		{"https://10.0.0.7:8443/k", "remote---10-0-0-7---f6d6287e9fd5", "https://10.0.0.7:8443/k"},
	} {
		if host, uri := parseRemote(c.url); host.remoteName() != c.name || uri != c.uri {
			t.Errorf("parseRemote(%q) = %s, %s", c.url, host.remoteName(), uri)
		}
	}
}

func TestParseUpstream(t *testing.T) {
	for _, c := range []struct {
		url, host string
		port      uint32
		ip, tls   bool
		header    string
		path      string
	}{
		{"http://orders.internal:8080", "orders.internal", 8080, false, false, "orders.internal:8080", ""},
		{"https://invoices.internal", "invoices.internal", 443, false, true, "invoices.internal", ""},
		{"https://Invoices.Internal:443", "invoices.internal", 443, false, true, "invoices.internal", ""},
		{"http://orders.internal:80", "orders.internal", 80, false, false, "orders.internal", ""},
		{"https://orders.internal:80", "orders.internal", 80, false, true, "orders.internal:80", ""},
		{"http://orders.internal:443", "orders.internal", 443, false, false, "orders.internal:443", ""},
		{"http://10.20.0.5:9000", "10.20.0.5", 9000, true, false, "10.20.0.5:9000", ""},
		{"https://[2001:DB8:0::1]:8443", "2001:db8::1", 8443, true, true, "[2001:db8::1]:8443", ""},
		{"https://[2001:0db8:0:0:0:0:0:1]/", "2001:db8::1", 443, true, true, "[2001:db8::1]", ""},
		{"http://[::ffff:10.0.0.1]:80/x", "10.0.0.1", 80, true, false, "10.0.0.1", "/x"},
		{"https://[::ffff:10.0.0.1]:8443", "10.0.0.1", 8443, true, true, "10.0.0.1:8443", ""},
		{"http://localhost", "localhost", 80, false, false, "localhost", ""},
		{"http://a/", "a", 80, false, false, "a", ""},
		{"http://a//", "a", 80, false, false, "a", ""},
		{"http://a/api/v1", "a", 80, false, false, "a", "/api/v1"},
		{"http://a/api/v1/", "a", 80, false, false, "a", "/api/v1"},
		{"http://a:8080//api//v1//", "a", 8080, false, false, "a:8080", "//api//v1"},
		{"http://a/a%20b", "a", 80, false, false, "a", "/a%20b"},
		{"http://a/v1/$x:8080@b", "a", 80, false, false, "a", "/v1/$x:8080@b"},
	} {
		u := parseUpstream(c.url)
		if u.host != c.host || u.port != c.port || u.ip != c.ip || u.tls != c.tls || u.hostHeader() != c.header || u.path != c.path {
			t.Errorf("parseUpstream(%q) = %+v with the host %q", c.url, u, u.hostHeader())
		}
	}
}
