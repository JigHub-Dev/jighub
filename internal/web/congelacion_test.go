package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

func TestVentanaDeCongelacionFrenaLaWeb(t *testing.T) {
	for _, trunk := range []string{"", "principal"} { // todo el proyecto y un solo tronco
		t.Run("tronco="+trunk, func(t *testing.T) {
			e := newSubEnv(t) // ana, dueña de «equipo», con el proyecto «jig»
			const page = "/equipo/jig/congelacion"
			const reason = "cierre de la entrega"
			until := time.Now().UTC().Add(72 * time.Hour).Format("2006-01-02T15:04")
			window := url.Values{"tronco": {trunk}, "hasta": {until}, "motivo": {reason}, "excepciones": {"ana"}}

			expect(t, e.get(t, page), 200, "Congelación", "Qué frena")
			owner := e.cookie
			e.addUser(t, "beto", "contributor", false)
			e.cookie = e.loginAs(t, "beto")
			e.cpost(t, page, window)
			if n := e.cuenta(t, `SELECT count(*) FROM freeze_windows`); n != 0 {
				t.Fatalf("un colaborador puso una ventana: %d", n)
			}
			e.cookie = owner
			expect(t, e.cpost(t, page, window), http.StatusSeeOther)
			expect(t, e.get(t, "/equipo/jig/tronco"), 200, "Ver la ventana", reason)

			w := e.upload(t, subForm("trae un documento"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"})
			if w.Code == http.StatusSeeOther || e.toy.lands() != 0 {
				t.Fatalf("subir con el tronco congelado: %d, lands %d", w.Code, e.toy.lands())
			}
			expect(t, e.postForm(t, revURL, revForm("B sobraba")), http.StatusForbidden, reason)
			if n := len(e.toy.revertsSent()); n != 0 {
				t.Fatalf("se revirtió con el tronco congelado: %d", n)
			}

			var id string
			if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM freeze_windows`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			// La regla que recorta el token: el tronco congelado sale de sus permisos, salvo con pase. La de todo el proyecto es el Freno.
			frozen := func() []string {
				ana, err := store.New(e.pl).GetUserByHandleLower(context.Background(), "ana")
				if err != nil {
					t.Fatal(err)
				}
				var p store.Project
				if err := e.pl.QueryRow(context.Background(), `SELECT project_id FROM freeze_windows`).Scan(&p.ID); err != nil {
					t.Fatal(err)
				}
				rule, err := congelacion.New(e.pl, nil).Troncos()(context.Background(), authz.ActorOf(ana), p, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if rule == nil {
					return nil
				}
				return rule.Menos
			}
			if got := strings.Join(frozen(), ","); got != trunk {
				t.Fatalf("troncos congelados %q, se esperaba %q", got, trunk)
			}

			expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {""}}), http.StatusSeeOther)
			if n := e.cuenta(t, `SELECT count(*) FROM freeze_passes`); n != 0 {
				t.Fatalf("un pase sin motivo: %d", n)
			}
			expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {"arreglo urgente"}}), http.StatusSeeOther)
			if w := e.upload(t, subForm("trae un documento"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"}); w.Code != http.StatusSeeOther {
				t.Fatalf("con pase: %d %.600s", w.Code, body(w))
			}
			if got := frozen(); got != nil {
				t.Fatalf("con pase no se limita: %v", got)
			}
			for _, action := range []string{"project.freeze.created", "project.freeze.pass", "project.freeze.entered"} {
				if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = $1`, action); n == 0 {
					t.Errorf("falta %s en la auditoría", action)
				}
			}

			expect(t, e.cpost(t, page+"/"+id+"/quitar", url.Values{}), http.StatusSeeOther)
			if n := e.cuenta(t, `SELECT count(*) FROM freeze_windows WHERE cancelled_at IS NULL`); n != 0 {
				t.Fatal("no se quitó")
			}
		})
	}
}
