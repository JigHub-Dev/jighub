package api_test

import (
	"context"
	"strconv"
	"testing"
)

// Una dirección traspasada contesta, a quien no puede ver el proyecto, lo mismo que una que nunca existió.
func TestDireccionTraspasadaNoSeDistingueDeUnaQueNoExiste(t *testing.T) {
	f := setup(t)
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO project_redirects (org_id, slug, project_id) VALUES ($1, 'antiguo', $2)`, f.org.ID, f.priv.ID); err != nil {
		t.Fatal(err)
	}
	for _, resto := range []string{"", "/rules", "/trash", "/freezes", "/access", "/properties", "/land-status", "/autolinks"} {
		moved, mobj, _, mh := f.get("/api/v1/projects/acme/antiguo"+resto, "")
		never, nobj, _, nh := f.get("/api/v1/projects/acme/jamas"+resto, "")
		if moved != never || errCode(mobj) != errCode(nobj) {
			t.Errorf("%q: la traspasada contesta %d %q y la que no existe %d %q", resto, moved, errCode(mobj), never, errCode(nobj))
		}
		// Cada petición gasta una sola vez del ritmo: el contador tampoco las distingue.
		a, _ := strconv.Atoi(mh.Get("X-RateLimit-Remaining"))
		b, _ := strconv.Atoi(nh.Get("X-RateLimit-Remaining"))
		if a != 0 && b != 0 && a-b != 1 {
			t.Errorf("%q: quedaban %d y luego %d", resto, a, b)
		}
	}
}
