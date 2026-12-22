package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

// El cambio de título y su registro («renamed», que lee titleSeen) van en la misma transacción: si falla uno, no queda el otro.
func TestTitleAndItsMarkGoTogether(t *testing.T) {
	e := newAvisosEnv(t)
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Antes", Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("a\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := func(how string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: tenía que fallar", how)
		}
		got, err := e.svc.Get(e.ctx, e.p, pr.Number)
		if err != nil {
			t.Fatal(err)
		}
		var marks int
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM conv_events WHERE kind = 'renamed'").Scan(&marks); err != nil {
			t.Fatal(err)
		}
		if got.Title != "Antes" || got.Rev != pr.Rev || marks != 0 {
			t.Fatalf("%s: título %q, versión %d, %d marcas", how, got.Title, got.Rev, marks)
		}
	}
	try := func(broken string) {
		t.Helper()
		title := "Después"
		_, err := e.svc.Rewrite(e.ctx, e.p, e.ana, pr.Number, &title, nil)
		unchanged("Rewrite sin "+broken, err)
		_, err = e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Title: title, Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("b\n")}}})
		unchanged("AddRevision sin "+broken, err)
	}
	exec("CREATE FUNCTION rota() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'rota'; END $$")
	exec("CREATE TRIGGER sin_marca BEFORE INSERT ON conv_events FOR EACH ROW WHEN (NEW.kind = 'renamed') EXECUTE FUNCTION rota()")
	try("marca")
	exec("DROP TRIGGER sin_marca ON conv_events")
	exec("CREATE TRIGGER sin_titulo BEFORE UPDATE OF title ON proposals FOR EACH ROW EXECUTE FUNCTION rota()")
	try("título")
}
