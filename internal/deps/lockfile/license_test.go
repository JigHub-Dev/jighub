package lockfile

import (
	"context"
	"strings"
	"testing"
)

func TestLicenciasDelBloqueo(t *testing.T) {
	cases := []struct{ path, src string }{
		{"package-lock.json", `{"lockfileVersion":3,"packages":{"":{},"node_modules/a":{"version":"1.0.0","license":"MIT"},
			"node_modules/b":{"version":"1.0.0","license":{"type":"ISC"}},"node_modules/c":{"version":"1.0.0","license":"` + strings.Repeat("x", 300) + `"}}}`},
		{"composer.lock", `{"packages":[{"name":"v/a","version":"1.0.0","license":["MIT"]},{"name":"v/b","version":"1.0.0","license":["ISC"]},{"name":"v/c","version":"1.0.0"}]}`},
	}
	for _, c := range cases {
		f, err := Parse(context.Background(), c.path, []byte(c.src))
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if len(f.Packages) != 3 || f.Packages[0].License != "MIT" || f.Packages[1].License != "ISC" || f.Packages[2].License != "" {
			t.Errorf("%s: %+v", c.path, f.Packages)
		}
	}
}
