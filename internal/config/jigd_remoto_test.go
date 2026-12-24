package config

import "testing"

func TestJigdRemoteURL(t *testing.T) {
	for _, c := range []struct{ public, url, want string }{
		{"https://jigd.jighub.dev", "http://127.0.0.1:7080", "https://jigd.jighub.dev"},
		{"", "https://jigd.ejemplo.com:7443", "https://jigd.ejemplo.com:7443"},
		{"https://203.0.113.7:7080", "", "https://203.0.113.7:7080"},
		{"", "", ""},
		{"http://127.0.0.1:7080", "http://127.0.0.1:7080", ""},
		{"https://127.0.0.1:7080", "", ""},
		{"https://localhost:7080", "", ""},
		{"https://jigd.localhost", "", ""},
		{"https://10.0.0.5:7080", "", "https://10.0.0.5:7080"},
		{"https://jigd:7080", "", "https://jigd:7080"},
		{"https://jigd.svc.cluster.local", "", "https://jigd.svc.cluster.local"},
		{"https://jig.acme.internal", "", "https://jig.acme.internal"},
		{"http://jigd:7080", "http://jigd:7080", ""},
		{"http://jigd.ejemplo.com", "", ""},
		{"https://ejemplo.com/jigd", "", ""},
	} {
		got := Config{JigdPublicURL: c.public, JigdURL: c.url}.JigdRemoteURL()
		if got != c.want {
			t.Errorf("public=%q url=%q: %q, se esperaba %q", c.public, c.url, got, c.want)
		}
	}
}
