package web

import "testing"

func TestArchivosGenerados(t *testing.T) {
	for rel, want := range map[string]bool{
		"package-lock.json": true, "a/b/Cargo.lock": true, "x_templ.go": true, "db/q.sql.go": true, "static/app.MIN.js": true,
		"package.json": false, "vendor/lib/x.go": false, "dist/app.js": false, "go.summary": false, "lock.go": false, "mapa.map": false,
	} {
		if got := isGenerated(rel); got != want {
			t.Errorf("%s: %v", rel, got)
		}
	}
}
