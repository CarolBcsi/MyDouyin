package media

import "testing"

// The line #193/#258 reports bring tells a proxy on this machine from one
// elsewhere, and a bypass list that takes 127.0.0.1 past it from one that
// does not: <local> is for names without a dot, not 127.0.0.1.
func TestSystemProxyShapeParts(t *testing.T) {
	t.Parallel()
	for server, want := range map[string]string{
		"127.0.0.1:7890":                         "local",
		"http=localhost:8080;https=[::1]:8080":   "local",
		"proxy.corp:8080":                        "remote",
		"http=127.0.0.1:7890;https=10.0.0.2:443": "remote",
	} {
		if got := proxyWhere(server); got != want {
			t.Errorf("proxyWhere(%q) = %s, want %s", server, got, want)
		}
	}
	for override, want := range map[string]bool{
		"localhost;127.*;10.*;<local>": true,
		"127.0.0.1":                    true,
		"<local>":                      false,
		"localhost;*.lan":              false,
		"":                             false,
	} {
		if got := bypassesLoopback(override); got != want {
			t.Errorf("bypassesLoopback(%q) = %v, want %v", override, got, want)
		}
	}
}
