package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

// marcadoresConHistoria dice además quién movió cada marcador y qué hay en el tronco.
type marcadoresConHistoria struct {
	marcadoresFijos
	quien string
}

func (m marcadoresConHistoria) MarkHistory(_ context.Context, _, name string) ([]jigd.MarkEvent, error) {
	tx, ok := m.marcadoresFijos[name]
	if !ok {
		return []jigd.MarkEvent{{Op: "delete", By: m.quien}}, nil
	}
	return []jigd.MarkEvent{{Op: "move", Tx: tx, By: m.quien}}, nil
}

func (m marcadoresConHistoria) Log(_ context.Context, _ string, from, to uint64, _ int) (jigd.LogResult, error) {
	var out jigd.LogResult
	for tx := to; tx >= from && tx > 0; tx-- {
		out.Records = append(out.Records, jigd.Record{Tx: tx, Motive: "arreglo\nmás detalle"})
	}
	return out, nil
}

func TestAvisosPorPatronDeMarcador(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	project := proyectoJig(t, e)
	jig := &marcadoresConHistoria{marcadoresFijos: marcadoresFijos{"entorno-prod": 1, "otro": 1}, quien: "ana"}
	svc := relwatch.New(e.pool(t), e.q, jig)
	// Seguido por su nombre y por el patrón: un solo aviso.
	if err := svc.Set(ctx, project, luis.ID, false, map[string]uint64{"entorno-*": 0, "entorno-prod": 1}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Prime(ctx, project, luis.ID, jig.marcadoresFijos); err != nil {
		t.Fatal(err)
	}
	sweep := func() {
		t.Helper()
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const avisos = `SELECT coalesce(sum(count), 0) FROM notifications`
	const con = `SELECT count(*) FROM notifications WHERE title LIKE $1 AND body LIKE $2`

	sweep()
	if n := e.cuenta(t, avisos); n != 0 {
		t.Fatalf("avisó sin cambios: %d", n)
	}
	jig.marcadoresFijos["entorno-prod"] = 3
	jig.marcadoresFijos["otro"] = 2
	sweep()
	sweep()
	if n := e.cuenta(t, avisos); n != 1 {
		t.Fatalf("avisos del movimiento: %d", n)
	}
	if n := e.cuenta(t, con, "@entorno-prod se movió de @1 a @3 %, por ana", "Entran: @3 arreglo; @2 arreglo"); n != 1 {
		t.Errorf("el aviso no dice de dónde, a dónde, quién o qué entra")
	}

	// Se crea uno que encaja y luego se borra.
	jig.marcadoresFijos["entorno-qa"] = 2
	sweep()
	if n := e.cuenta(t, con, "Se creó @entorno-qa en @2 %", ""); n != 1 {
		t.Errorf("no avisó de la creación")
	}
	delete(jig.marcadoresFijos, "entorno-qa")
	sweep()
	if n := e.cuenta(t, con, "Se borró @entorno-qa (estaba en @2) %", ""); n != 1 {
		t.Errorf("no avisó del borrado")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM release_watches WHERE marker = 'entorno-*'`); n != 1 {
		t.Errorf("el patrón dejó de vigilarse")
	}

	// Lo que mueve quien sigue no le avisa.
	e.sql(t, `DELETE FROM notifications`)
	jig.quien = "luis"
	jig.marcadoresFijos["entorno-prod"] = 2
	sweep()
	if n := e.cuenta(t, avisos); n != 0 {
		t.Errorf("avisó a quien lo movió: %d", n)
	}

	// Seguir y dejar desde la lista de marcadores.
	e.sessionFor(t, luis.ID)
	const one = "/equipo/jig/avisos-de-version/marcador"
	if w := e.post(t, one, url.Values{"nombre": {"entorno-*"}, "seguir": {"0"}}, nil); w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "/troncos") {
		t.Fatalf("dejar de seguir: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, `SELECT count(*) FROM release_watches WHERE marker = 'entorno-*'`); n != 0 {
		t.Errorf("sigue vigilando el patrón")
	}
}
