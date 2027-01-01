package gateway

import "github.com/symplegate/symplegate/internal/model"

// Port returns the port of the public listener of a gateway (spec 011, The
// Gateway kind).
func Port(g *model.Gateway) uint32 {
	if p := g.Listener.V.Port; p.Set() {
		return uint32(p.V)
	}
	return 8080
}

// TrustedProxies returns the number of proxies in front of a gateway that
// append to X-Forwarded-For.
func TrustedProxies(g *model.Gateway) uint32 {
	if p := g.Listener.V.TrustedProxies; p.Set() {
		return uint32(p.V)
	}
	return 1
}

// MaxSubscriptions returns how many files an Envoy may watch at the same time
// (spec 003, File subscriptions).
func MaxSubscriptions(g *model.Gateway) int64 {
	if e := g.Envoy.V; e != nil && e.MaxSubscriptions.Set() {
		return e.MaxSubscriptions.V
	}
	return 60
}

// LogLevel returns the level at which the instances of a definition write
// lines (spec 003, Logging of custom policies).
func LogLevel(g *model.Gateway, definition string) string {
	if v, _ := StatedLogLevel(g, definition); v.Set() {
		return v.V
	}
	return "info"
}

// StatedLogLevel returns the value of a gateway that sets that level, one
// that is not set if it has none, and false if a finding leaves it open.
func StatedLogLevel(g *model.Gateway, definition string) (model.Value[string], bool) {
	l := g.Logging.V
	if l == nil {
		return model.Value[string]{}, !g.Logging.Unknown
	}
	v := l.Level
	if own, ok := l.Policies.V[definition]; ok {
		v = own
	}
	return v, !g.Logging.Unknown && !l.Policies.Unknown && !v.Unknown
}
