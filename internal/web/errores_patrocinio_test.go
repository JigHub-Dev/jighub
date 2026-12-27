package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La página de patrocinar, cuando le falta una lectura, lo dice y no sigue.
func TestPaginaDePatrocinarSinLectura(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	expect(t, e.cpost(t, "/ajustes/patrocinio", url.Values{"activa": {"on"}, "titular": {"Apoya"}, "moneda": {"EUR"},
		"nivel_nombre_0": {"Café"}, "nivel_monto_0": {"5"}}), http.StatusSeeOther)
	ana := mustUser(t, e, "ana")
	prof, err := e.q.GetSponsorProfileOfUser(ctx, &ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	tiers, _ := e.q.ListSponsorTiers(ctx, prof.ID)
	beto := e.addUser(t, "beto", "", false)
	e.sessionFor(t, beto.ID)
	const path = "/u/ana/patrocinar"
	expect(t, e.get(t, path), http.StatusOK, `name="nivel"`)
	e.sql(t, `ALTER TABLE user_blocks RENAME TO user_blocks_fuera`)
	b := expect(t, e.get(t, path), http.StatusOK, "No pudimos comprobar si puedes patrocinar")
	if strings.Contains(b, `name="nivel"`) {
		t.Error("sin la lectura no se ofrece el formulario")
	}
	expect(t, e.cpost(t, path, url.Values{"nivel": {tiers[0].ID.String()}, "periodicidad": {"mensual"}, "privacidad": {"publico"}}), http.StatusSeeOther)
	var n int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM sponsorships`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sin la lectura no se guarda nada: %d %v", n, err)
	}
}
