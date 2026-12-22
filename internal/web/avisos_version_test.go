package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

func proyectoJig(t *testing.T, e *env) (id uuid.UUID) {
	t.Helper()
	if err := e.pool(t).QueryRow(context.Background(), `SELECT id FROM projects WHERE slug = 'jig'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// marcadoresFijos es un jig que dice dónde está cada marcador móvil.
type marcadoresFijos map[string]uint64

func (m marcadoresFijos) Markers(context.Context, string) (jigd.MarkersResult, error) {
	var out jigd.MarkersResult
	for name, tx := range m {
		out.Markers = append(out.Markers, jigd.MarkerInfo{Name: name, Kind: "moving", Tx: tx})
	}
	return out, nil
}

func TestAvisosDeVersionYMarcador(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	const page = "/equipo/jig/avisos-de-version"

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Errorf("sin sesión se ve el formulario")
	}
	e.sessionFor(t, luis.ID)
	if w := e.post(t, page, url.Values{"versiones": {"1"}, "marcador": {"no-existe"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %s", w.Code, body(w))
	}
	// Un marcador que no existe no se guarda.
	if n := e.cuenta(t, `SELECT count(*) FROM release_watches`); n != 1 {
		t.Fatalf("vigilancias: %d", n)
	}

	// Publicar una versión avisa a quien la esperaba, no a quien la publica.
	e.cookie = owner
	if w := e.post(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"3"}, "accion": {"publicar"}}, nil); w.Code >= 400 {
		t.Fatalf("publicar: %d %s", w.Code, body(w))
	}
	const notices = `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE n.kind = $1 AND u.handle = $2`
	if n := e.cuenta(t, notices, "version-nueva", "luis"); n != 1 {
		t.Errorf("avisos de la versión a luis: %d", n)
	}
	if n := e.cuenta(t, notices, "version-nueva", "ana"); n != 0 {
		t.Errorf("quien publica se avisó a sí misma")
	}

	// El marcador: solo avisa cuando cambia, una vez, y al borrarse se deja de vigilar.
	p, err := e.q.GetProjectByID(ctx, proyectoJig(t, e))
	if err != nil {
		t.Fatal(err)
	}
	marks := marcadoresFijos{"produccion": 1}
	svc := relwatch.New(e.pool(t), e.q, marks)
	if err := svc.Set(ctx, p.ID, luis.ID, true, map[string]uint64{"produccion": 1}); err != nil {
		t.Fatal(err)
	}
	sweep := func() {
		t.Helper()
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if n := e.cuenta(t, notices, "marcador-movido", "luis"); n != 0 {
		t.Errorf("avisó sin moverse: %d", n)
	}
	marks["produccion"] = 2
	sweep()
	sweep()
	if n := e.cuenta(t, `SELECT coalesce(sum(count), 0) FROM notifications WHERE kind = 'marcador-movido'`); n != 1 {
		t.Errorf("avisos del movimiento: %d", n)
	}
	delete(marks, "produccion")
	sweep()
	if n := e.cuenta(t, `SELECT count(*) FROM release_watches WHERE marker <> ''`); n != 0 {
		t.Errorf("sigue vigilando un marcador borrado")
	}

	// Quien deja de poder leer el proyecto no recibe nada.
	marks["produccion"] = 2
	if err := svc.Set(ctx, p.ID, luis.ID, false, map[string]uint64{"produccion": 2}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	e.sql(t, `DELETE FROM notifications`)
	marks["produccion"] = 3
	sweep()
	if n := e.cuenta(t, `SELECT count(*) FROM notifications`); n != 0 {
		t.Errorf("avisó a quien ya no lee el proyecto: %d", n)
	}
}

func TestAvisosDeVersionTope(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	many := map[string]uint64{}
	for i := range relwatch.MaxMarkers + 1 {
		many[string(rune('a'+i))] = 1
	}
	if err := relwatch.New(e.pool(t), e.q, marcadoresFijos{}).Set(ctx, proyectoJig(t, e), luis.ID, false, many); err != relwatch.ErrLimit {
		t.Errorf("pasarse del tope: %v", err)
	}
}
