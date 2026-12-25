package config

import "testing"

func TestPublicTLS(t *testing.T) {
	for _, tc := range []struct {
		url  string
		dev  bool
		want bool
	}{
		{"https://jighub.example.com", false, true},
		{"https://jighub.example.com", true, false},
		{"http://jighub.example.com", false, false},
		{"https://localhost:8443", false, false},
		{"https://app.localhost", false, false},
		{"https://127.0.0.1:8443", false, false},
		{"https://[::1]:8443", false, false},
		{"https://LOCALHOST", false, false},
		{"https://localhost.", false, false},
		{"https://0.0.0.0:8443", false, false},
	} {
		if got := (Config{BaseURL: tc.url, Dev: tc.dev}).PublicTLS(); got != tc.want {
			t.Errorf("%s (dev %v): %v, se esperaba %v", tc.url, tc.dev, got, tc.want)
		}
	}
}
