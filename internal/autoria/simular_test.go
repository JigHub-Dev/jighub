package autoria

import "testing"

func TestLosPatronesDeZonaSonLosDeJig(t *testing.T) {
	for _, x := range []struct {
		pattern, file string
		want          bool
	}{
		{"migrations/**", "migrations/a.sql", true},
		{"migrations/**", "migrations/x/a.sql", true},
		{"**/*.sql", "a.sql", true},
		{"**/*.sql", "db/x/A.SQL", true},
		{"pagos/*", "pagos/x/y.go", false},
		{"pagos/*.go", "pagos/y.go", true},
		{"a/**/b", "a/b", true},
		{"a/?.go", "a/ab.go", false},
		{"go.mod", "sub/go.mod", false},
	} {
		z, err := CompileZone([]string{x.pattern})
		if err != nil {
			t.Fatal(err)
		}
		if got := z[0].Match(x.file); got != x.want {
			t.Errorf("%s contra %s: %v", x.pattern, x.file, got)
		}
	}
	for _, bad := range []string{"", "/a", "a//b", "a/**x", "[ab]"} {
		if _, err := CompileZone([]string{bad}); err == nil {
			t.Errorf("%q debería no valer", bad)
		}
	}
}
