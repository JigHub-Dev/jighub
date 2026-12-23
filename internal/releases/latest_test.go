package releases

import "testing"

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v2.0.0", "v1.0.1", true},
		{"v1.0.1", "v2.0.0", false},
		{"v1.10", "v1.9", true},
		{"v1.0", "v1.0.0", false},
		{"v2.0.0", "v2.0.0-rc1", true},
		{"v2.0.0-rc2", "v2.0.0-rc1", false}, // entre dos con cola manda la fecha
		{"v1450", "v1396-r2", true},
		{"release-2", "release-1", true},
		{"cli-v1", "lib-v9", false},
		{"diciembre", "v1", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
