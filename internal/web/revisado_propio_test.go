package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// En un cambio propio la página no ofrece el visto bueno, dice por qué, y enviarlo a mano no deja nada.
func TestSinVistoBuenoSobreLoPropio(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana escribió @2
	ctx := context.Background()
	base := "/equipo/jig/cambio/2"
	for _, path := range []string{base, base + "/revision"} {
		b := body(e.get(t, path))
		if !strings.Contains(b, "el visto bueno lo da otra persona") || strings.Contains(b, "Marcar como revisado") || strings.Contains(b, `value="ok"`) {
			t.Errorf("%s ofrece el visto bueno sobre lo propio", path)
		}
	}
	if b := body(e.get(t, base+"/comentarios.json")); !strings.Contains(b, `"ownChange":true`) {
		t.Errorf("la isla no sabe que es propio: %s", b)
	}
	w := e.post(t, base+"/revision", url.Values{"estado": {"ok"}}, nil)
	// El aviso «propio» es el de review.ErrOwnChange: el servidor encontró el cambio y lo rechazó por ser de quien lo manda.
	if got := strings.Join(w.Header().Values("Set-Cookie"), ";"); w.Code != http.StatusSeeOther || !strings.Contains(got, "jighub_flash=propio;") {
		t.Fatalf("enviar a mano: %d %q", w.Code, got)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := e.q.ListReviews(ctx, store.ListReviewsParams{ProjectID: p.ID, Tx: 2}); err != nil || len(rows) != 0 {
		t.Errorf("quedó una revisión: %+v %v", rows, err)
	}
}
