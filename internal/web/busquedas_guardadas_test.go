package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/searchwatch"
	"jighub/internal/store"
)

func TestBusquedasGuardadas(t *testing.T) {
	e := globalEnv(t)
	ctx := context.Background()
	owner := e.cookie
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luis.ID)
	defer func() { e.cookie = owner }()

	if w := e.post(t, "/ajustes/busquedas", url.Values{"q": {"hola"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %s", w.Code, body(w))
	}
	expect(t, e.get(t, "/ajustes/busquedas"), 200, "Búsquedas guardadas", ">hola</a>")

	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip) SELECT id, 2 FROM projects WHERE slug = 'jig'
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 2`)
	svc := searchwatch.New(e.pool(t), e.q, fakejigd.New(t, busqRepo(0)).Client)
	sweep := func() {
		t.Helper()
		e.sql(t, `UPDATE code_searches SET checked_at = 'epoch'`)
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// forget hace como si las coincidencias de ahora hubieran entrado después del último pase.
	forget := func() { e.sql(t, `UPDATE code_search_state SET seen = '', tx = 1`) }
	const notices = `SELECT count(*) FROM notifications WHERE kind = 'busqueda-nueva' AND user_id = $1`

	sweep() // lo que ya había no avisa
	if n := e.cuenta(t, notices, luis.ID); n != 0 {
		t.Fatalf("el primer pase avisó: %d", n)
	}
	// Solo se mira lo que luis puede leer: de lo privado ajeno no se apunta nada.
	if n := e.cuenta(t, `SELECT count(*) FROM code_search_state s JOIN projects p ON p.id = s.project_id WHERE p.slug <> 'jig'`); n != 0 {
		t.Errorf("se miraron proyectos que no lee: %d", n)
	}
	forget()
	sweep()
	if n := e.cuenta(t, notices, luis.ID); n != 1 {
		t.Fatalf("avisos: %d", n)
	}
	sweep() // sin nada nuevo no repite
	if n := e.cuenta(t, `SELECT sum(count) FROM notifications WHERE kind = 'busqueda-nueva'`); n != 1 {
		t.Errorf("repite: %d", n)
	}

	// Pierde el acceso: ni aviso ni recuento.
	e.sql(t, `DELETE FROM notifications`)
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	forget()
	sweep()
	if n := e.cuenta(t, notices, luis.ID); n != 0 {
		t.Errorf("avisa de lo que ya no lee: %d", n)
	}

	// Lo de otra persona no se puede quitar.
	var id string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM code_searches`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.cookie = owner
	if w := e.post(t, "/ajustes/busquedas/"+id+"/borrar", nil, nil); w.Code != http.StatusNotFound {
		t.Errorf("quitar la de otro: %d", w.Code)
	}
	e.sessionFor(t, luis.ID)
	if w := e.post(t, "/ajustes/busquedas/"+id+"/borrar", nil, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("quitar: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT (SELECT count(*) FROM code_searches) + (SELECT count(*) FROM code_search_state)`); n != 0 {
		t.Errorf("quedan %d filas", n)
	}
}
