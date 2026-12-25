package web_test

import (
	"context"
	"testing"
)

// Lo que entró en el derivado con jig no lo miró jighub: al proponerlo, y al subir otra versión, la web pide marcar la ruta.
func TestLaClaveDelDerivadoPideCasillaAlProponerYAlActualizar(t *testing.T) {
	e, fork := privateFork(t)
	lastJigd.conReglas()
	uno, dos := claveDeMentira(), "AKIA"+"H3JV8NQ5TB6SYFUC"
	tree(map[string]string{"acme.jig-bea:1:a.go": "x\n", "acme.jig-bea:3:a.go": uno + "\n", "acme.jig-bea:5:a.go": uno + "\n" + dos + "\n", "jig:3:a.go": "x\n"})
	const casilla = `name="secreto" value="a.go"`
	revs := func() (n int) {
		t.Helper()
		if err := e.pl.QueryRow(context.Background(), `SELECT coalesce(sum(rev), 0) FROM proposals WHERE project_id = $1`, e.origin.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	unseen(t, expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String())), 422, casilla, `value="derivado" checked`), uno)
	if n := revs(); n != 0 {
		t.Fatalf("no debía abrirse: %d", n)
	}
	expect(t, e.cpost(t, derivedList, derivedForm(fork.ID.String(), "secreto", "a.go")), 303)

	update := derivedForm(fork.ID.String(), "version", "1", "hasta", "5")
	unseen(t, expect(t, e.cpost(t, derivedOne+"/actualizar", update), 422, casilla, `value="derivado" checked`), uno, dos)
	if n := revs(); n != 1 {
		t.Fatalf("no debía subirse otra versión: %d", n)
	}
	update.Set("secreto", "a.go")
	expect(t, e.cpost(t, derivedOne+"/actualizar", update), 303)
	if rev, _, to, _ := e.sourceRange(t); rev != 2 || to != 5 {
		t.Fatalf("versión 2: %d hasta @%d", rev, to)
	}
}
