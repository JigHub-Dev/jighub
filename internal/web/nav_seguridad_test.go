package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// La pestaña «Seguridad» la ve quien lee el proyecto, con Dependencias; «Claves» y «Análisis» solo quien lo mantiene.
func TestPestanaSeguridadPorPermiso(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	const home, deps, claves = "/equipo/jig/dependencias", `href="/equipo/jig/dependencias"`, `href="/equipo/jig/claves"`
	const analisis = `href="/equipo/jig/analisis"`

	owner := body(e.get(t, home))
	mustContain(t, "quien mantiene", owner, "Seguridad", deps, claves, analisis)

	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, other.ID)
	reader := body(e.get(t, home))
	mustContain(t, "quien solo lee", reader, "Seguridad", deps, `href="/equipo/jig/reportes-de-seguridad"`)
	mustNotContain(t, "quien solo lee", reader, claves, analisis)
}
