package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"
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
			expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {""}}), http.StatusSeeOther)
			if n := e.cuenta(t, `SELECT count(*) FROM freeze_passes`); n != 0 {
				t.Fatalf("un pase sin motivo: %d", n)
			}
			expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {"arreglo urgente"}}), http.StatusSeeOther)
			if w := e.upload(t, subForm("trae un documento"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"}); w.Code != http.StatusSeeOther {
				t.Fatalf("con pase: %d %.600s", w.Code, body(w))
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
