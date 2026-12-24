package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/store"
)

const (
	derivedList = "/equipo/jig/propuestas"
	derivedOne  = "/equipo/jig/propuestas/1"
)

// privateFork es un derivado privado de bea, en otra organización, cortado en @1, con un archivo que no va en lo propuesto.
func privateFork(t *testing.T) (*deriveEnv, store.Project) {
	t.Helper()
	e := newDeriveEnv(t)
	fork := e.forked(t, "1")
	tree(map[string]string{"acme.jig-bea:1:a.go": "x\n", "acme.jig-bea:3:a.go": "y\n", "acme.jig-bea:5:a.go": "z\n", "jig:3:a.go": "x\n",
		"acme.jig-bea:3:secreto.txt": "NO-SE-VE\n"})
	return e, fork
}

func derivedForm(fork string, extra ...string) url.Values {
	f := url.Values{"titulo": {"Desde acme"}, "modo": {"derivado"}, "derivado": {fork}}
	for i := 0; i+1 < len(extra); i += 2 {
		f.Set(extra[i], extra[i+1])
	}
	return f
}

func (e *deriveEnv) sourceRange(t *testing.T) (rev, from, to int, trunk string) {
	t.Helper()
	err := e.pl.QueryRow(context.Background(), `SELECT rev, source_from_tx, source_to_tx, source_trunk FROM proposals WHERE project_id = $1 AND number = 1`,
		e.origin.ID).Scan(&rev, &from, &to, &trunk)
	if err != nil {
		t.Fatal(err)
	}
	return rev, from, to, trunk
}

// Basta con elegir el derivado: el rango sale del corte y de la punta. Para actualizar, el comienzo es el de la versión anterior.
func TestProponerEligiendoElDerivadoYActualizar(t *testing.T) {
	e, fork := privateFork(t)
	expect(t, e.get(t, derivedList+"/nueva?derivado=acme/jig-bea"), 200, "Derivado y tronco", "acme/jig-bea, principal")
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 303)
	if rev, from, to, trunk := e.sourceRange(t); rev != 1 || from != 1 || to != 3 || trunk != "" {
		t.Fatalf("versión 1: %d @%d..@%d %q", rev, from, to, trunk)
	}
	expect(t, e.cpost(t, derivedOne+"/actualizar", derivedForm(fork.ID.String(), "version", "1", "hasta", "5")), 303)
	if rev, from, to, _ := e.sourceRange(t); rev != 2 || from != 1 || to != 5 {
		t.Fatalf("versión 2: %d @%d..@%d", rev, from, to)
	}

	// Quien mantiene ve el archivo propuesto y nada más del derivado, ni su nombre.
	e.member(t, "caro")
	e.cookie = e.loginAs(t, "caro")
	for _, path := range []string{derivedList, derivedOne, derivedOne + "/archivos", derivedOne + "/versiones", derivedOne + ".patch"} {
		unseen(t, expect(t, e.get(t, path), 200), "NO-SE-VE", "secreto.txt", "jig-bea")
	}
	expect(t, e.get(t, derivedOne+".patch"), 200, "a.go")
}

// Un derivado recién hecho no tiene nada que proponer, y se dice así, no como un rango mal escrito.
func TestProponerDesdeUnDerivadoSinCambiosLoDice(t *testing.T) {
	e := newDeriveEnv(t)
	fork := e.forked(t, "3")
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 422, "No hay nada que proponer", "después de @3")
}

func TestElDerivadoAjenoNoSirveParaActualizar(t *testing.T) {
	e, fork := privateFork(t)
	ctx := context.Background()
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 303)
	bea := e.cookie
	refused := func() {
		t.Helper()
		for _, value := range []string{fork.ID.String(), fork.ID.String() + ":v2"} {
			expect(t, e.cpost(t, derivedOne+"/actualizar", derivedForm(value, "version", "1", "hasta", "5")), 422, "no es un derivado tuyo")
		}
		if rev, _, to, _ := e.sourceRange(t); rev != 1 || to != 3 {
			t.Fatalf("no debía subirse nada: versión %d hasta @%d", rev, to)
		}
	}

	// Quien puede unir en el original puede subir versiones, pero no leer un derivado privado que no es suyo.
	e.member(t, "caro")
	e.cookie = e.loginAs(t, "caro")
	unseen(t, expect(t, e.get(t, derivedOne+"/actualizar"), 200), "jig-bea")
	refused()

	// Quien la propuso y ya no puede entrar cambios en su derivado tampoco lee más de él.
	me := mustUser(t, e.env, "bea")
	for _, q := range []string{`DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`} {
		id := fork.ID
		if q[len("DELETE FROM ")] == 'o' {
			id = e.acme.ID
		}
		if _, err := e.pl.Exec(ctx, q, id, me.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.cookie = bea
	unseen(t, expect(t, e.get(t, derivedList+"/nueva"), 200), "acme/jig-bea, principal")
	refused()
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 422, "no es un derivado tuyo")
}

// El SSO de la organización del derivado también frena en la web: sin sesión de SSO no se ofrece ni se propone desde él.
func TestElSSODeLaOrganizacionDelDerivadoFrenaEnLaWeb(t *testing.T) {
	e, fork := privateFork(t)
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 303)
	admin := e.addUser(t, "raiz", "", true) // en la nube la política solo vale con una conexión puesta por la administración
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed, state, created_by)
VALUES ($1, 'https://idp.example.com', 'c', '\x00', 'active', $2)`, e.acme.ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	exigirSSO(t, e.env, e.acme.ID)
	unseen(t, expect(t, e.get(t, derivedList+"/nueva"), 200), "acme/jig-bea, principal")
	expect(t, e.cpost(t, derivedOne+"/actualizar", derivedForm(fork.ID.String(), "version", "1", "hasta", "5")), 422, "no es un derivado tuyo")
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 422, "no es un derivado tuyo")
	if rev, _, to, _ := e.sourceRange(t); rev != 1 || to != 3 {
		t.Fatalf("no debía subirse nada: versión %d hasta @%d", rev, to)
	}
}
