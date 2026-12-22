package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// postCortado es postForm con una petición que se puede cortar a mitad.
func (e *env) postCortado(ctx context.Context, path string, form url.Values) {
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	e.h.ServeHTTP(httptest.NewRecorder(), r)
}

// Ataque: quien guarda o revierte cierra la pestaña cuando jig ya tiene la petición. El cambio entra igual y tiene que constar en
// la auditoría.
func TestCortarAlGuardarNoPierdeLaAuditoria(t *testing.T) {
	e, toy := newEdEnv(t)
	tip := toy.tipN()
	ctx, cortar := context.WithCancel(context.Background())
	defer cortar()
	toy.mu.Lock()
	toy.onLand = cortar
	toy.mu.Unlock()
	e.postCortado(ctx, "/equipo/jig/editar", edForm("guardar", tip, "", "", "nuevo.txt", "hola\n", "archivo nuevo"))
	if ctx.Err() == nil || toy.tipN() != tip+1 {
		t.Fatalf("el land debía llegar a jig y cortarse la petición: %v, @%d", ctx.Err(), toy.tipN())
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'code.create' AND result = 'ok'`); n != 1 {
		t.Errorf("líneas de auditoría del guardado cortado: %d", n)
	}
}

func TestCortarAlRevertirNoPierdeLaAuditoria(t *testing.T) {
	e, toy := newEdEnv(t)
	ctx, cortar := context.WithCancel(context.Background())
	defer cortar()
	toy.mu.Lock()
	toy.onRevert = cortar
	toy.mu.Unlock()
	e.postCortado(ctx, revURL, revForm("B sobraba"))
	if ctx.Err() == nil || len(toy.revertsSent()) != 1 {
		t.Fatalf("el revert debía llegar a jig y cortarse la petición: %v", ctx.Err())
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'code.revert'`); n != 1 {
		t.Errorf("líneas de auditoría de la reversión cortada: %d", n)
	}
}

// La comprobación de la aprobación de zona que aún espera no dice a quien no es miembro su número ni quién pidió la unión.
func TestAprobacionDeZonaNoSeNombraAQuienNoEsMiembro(t *testing.T) {
	e := retirarEnv(t)
	ana := mustUser(t, e, "ana")
	if _, err := e.pool(t).Exec(context.Background(), `WITH nueva AS (
		INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id, pending_approval, pending_by_id, pending_by_name)
		SELECT p.id, 1, 'x', 1, 'user', $1, 'ana', p.org_id, 'A77', $1, 'uniquien' FROM projects p WHERE p.slug = 'jig' RETURNING id)
		INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'ana' FROM nueva`, ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	const url, titulo = "/equipo/jig/propuestas/1", "Espera la aprobación de una zona protegida"
	expect(t, e.get(t, url), 200, titulo, "A77", "La unió uniquien")
	e.cookie = nil
	w := e.get(t, url)
	b := body(w)
	if w.Code != http.StatusOK || !strings.Contains(b, titulo) || strings.Contains(b, "A77") || strings.Contains(b, "uniquien") {
		t.Errorf("sin cuenta: %d, A77=%v, quién unió=%v", w.Code, strings.Contains(b, "A77"), strings.Contains(b, "uniquien"))
	}
}

// Quien escribió la propuesta ve el motivo del rechazo aunque no sea miembro; un tercero, no. Ninguno ve quién ni el número.
func TestMotivoDelRechazoSoloParaLaAutora(t *testing.T) {
	e := retirarEnv(t)
	ctx := context.Background()
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	eva, nora := mk("eva"), mk("nora")
	for _, sql := range []string{
		`UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`,
		`WITH nueva AS (
			INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id)
			SELECT p.id, 1, 'x', 1, 'user', u.id, u.handle, p.org_id FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'eva' RETURNING id)
			INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'eva' FROM nueva`,
		`INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
			SELECT p.id, 'proposal', '1', 'proposal_merge_rejected', 'system', 'jighub', '{"approval":"A77","by":"quienrechaza","reason":"falta una prueba"}' FROM projects p WHERE p.slug = 'jig'`,
	} {
		if _, err := e.pool(t).Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		who    store.User
		reason bool
	}{{eva, true}, {nora, false}} {
		e.sessionFor(t, c.who.ID)
		w := e.get(t, "/equipo/jig/propuestas/1")
		b := body(w)
		if w.Code != http.StatusOK || !strings.Contains(b, "se rechazó") || strings.Contains(b, "falta una prueba") != c.reason {
			t.Errorf("%s: %d, motivo=%v", c.who.Handle, w.Code, strings.Contains(b, "falta una prueba"))
		}
		if strings.Contains(b, "A77") || strings.Contains(b, "quienrechaza") {
			t.Errorf("%s ve el número o quién rechazó", c.who.Handle)
		}
	}
}
