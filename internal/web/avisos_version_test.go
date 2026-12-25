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

// Un aviso de versión que no se pudo escribir lo repite la pasada siguiente, una sola vez.
func TestAvisosDeVersionSeReintentan(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProjectByID(ctx, proyectoJig(t, e))
	if err != nil {
		t.Fatal(err)
	}
	svc := relwatch.New(e.pool(t), e.q, marcadoresFijos{})
	if err := svc.Set(ctx, p.ID, luis.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `CREATE FUNCTION sin_avisos() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sin avisos'; END $$`)
	e.sql(t, `CREATE TRIGGER sin_avisos BEFORE INSERT ON notifications FOR EACH ROW EXECUTE FUNCTION sin_avisos()`)

	e.cookie = owner
	if w := e.post(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"3"}, "accion": {"publicar"}}, nil); w.Code >= 400 {
		t.Fatalf("publicar: %d %s", w.Code, body(w))
	}
	e.sql(t, `DROP TRIGGER sin_avisos ON notifications`)

	pasada := func() {
		t.Helper()
		e.sql(t, `UPDATE release_notices_pending SET tried_at = now() - interval '1 hour'`)
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const avisos = `SELECT coalesce(sum(count), 0) FROM notifications WHERE kind = 'version-nueva' AND user_id = (SELECT id FROM users WHERE handle = 'luis')`
	pasada()
	pasada()
	if n := e.cuenta(t, avisos); n != 1 {
		t.Errorf("tras las pasadas, avisos a luis: %d, quería uno", n)
	}
}

// Si no se puede leer a quién contar que su arreglo salió, o no se puede escribir el aviso, lo repite la pasada: una sola vez.
func TestAvisoDeArregloSeReintenta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	publicar := func(etiqueta, cambio string) {
		t.Helper()
		e.cookie = owner
		if w := e.post(t, "/equipo/jig/versiones", url.Values{"etiqueta": {etiqueta}, "cambio": {cambio}, "accion": {"publicar"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("publicar %s: %d %s", etiqueta, w.Code, body(w))
		}
	}
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Falla"}, "body": {"texto"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("issue: %d", w.Code)
	}
	e.sql(t, `UPDATE issues SET author_id = (SELECT id FROM users WHERE handle = 'luis'), state = 'closed', close_reason = 'resolved' WHERE number = 1`)
	publicar("v1", "1")
	e.sql(t, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state)
		SELECT id, id, 1, 2, 'fixes', 'closed' FROM projects WHERE slug = 'jig'`)
	// La lectura de las reversiones falla en cuanto v2 está publicada, que es cuando se mira a quién avisar.
	e.sql(t, `ALTER TABLE proposal_undos RENAME TO proposal_undos_fuera`)
	e.sql(t, `CREATE FUNCTION sin_lectura() RETURNS SETOF proposal_undos_fuera LANGUAGE plpgsql AS $$ BEGIN
		IF EXISTS (SELECT 1 FROM releases WHERE tag = 'v2') THEN RAISE EXCEPTION 'sin lectura'; END IF; END $$`)
	e.sql(t, `CREATE VIEW proposal_undos AS SELECT * FROM proposal_undos_fuera UNION ALL SELECT * FROM sin_lectura()`)
	publicar("v2", "2") // @3 revierte @2: la versión va antes
	e.sql(t, `DROP VIEW proposal_undos`)
	e.sql(t, `DROP FUNCTION sin_lectura()`)
	e.sql(t, `ALTER TABLE proposal_undos_fuera RENAME TO proposal_undos`)

	svc := relwatch.New(e.pool(t), e.q, marcadoresFijos{})
	pasada := func() {
		t.Helper()
		e.sql(t, `UPDATE release_fixes_pending SET tried_at = now() - interval '1 hour'`)
		e.sql(t, `UPDATE release_notices_pending SET tried_at = now() - interval '1 hour'`)
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const avisos = `SELECT coalesce(sum(count), 0) FROM notifications WHERE subject = 'version v2 issue 1' AND user_id = (SELECT id FROM users WHERE handle = 'luis')`
	e.sql(t, `CREATE FUNCTION sin_avisos() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sin avisos'; END $$`)
	e.sql(t, `CREATE TRIGGER sin_avisos BEFORE INSERT ON notifications FOR EACH ROW EXECUTE FUNCTION sin_avisos()`)
	pasada()
	e.sql(t, `DROP TRIGGER sin_avisos ON notifications`)
	pasada()
	pasada()
	if n := e.cuenta(t, avisos); n != 1 {
		t.Errorf("avisos del arreglo a %s: %d, quería uno", luis.Handle, n)
	}
}
