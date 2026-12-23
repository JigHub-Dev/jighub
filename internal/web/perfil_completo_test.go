package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Perfil completo: estado, enlaces, listas de proyectos destacados y feed Atom (docs/COMUNIDAD-WEB.md, «Perfil completo»).

// publicJig deja público el proyecto equipo/jig y lo devuelve.
func publicJig(t *testing.T, e *env) store.Project {
	t.Helper()
	ctx := context.Background()
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	return jig
}

func starFor(t *testing.T, e *env, handle string, p store.Project) {
	t.Helper()
	u := mustUser(t, e, handle)
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO stars (user_id, project_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, u.ID, p.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPerfilEstadoYEnlaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	publicJig(t, e)
	anon := &env{h: e.h, q: e.q}

	expect(t, e.get(t, "/ajustes/perfil"), 200, "Estado", "Disponibilidad", "Enlaces", "Etiqueta del enlace 1", "Dirección del enlace 5")

	good := url.Values{
		"estado": {"revisando propuestas"}, "disponibilidad": {"ocupada"},
		"enlace_etiqueta": {"Mi sitio", "", "Código"}, "enlace_url": {"https://ana.example/web", "", "https://git.example/ana"},
	}
	expect(t, e.cpost(t, "/u/ana/presentacion", good), 303)
	b := expect(t, anon.get(t, "/u/ana"), 200, "revisando propuestas", "Ocupada", `rel="ugc nofollow noopener me"`, "https://ana.example/web", "Mi sitio", "Código",
		`<link rel="alternate" type="application/atom+xml" href="/u/ana.atom"`)
	if strings.Contains(b, "(declarada)") {
		t.Error("la disponibilidad de una persona no se rotula declarada")
	}

	// Una dirección que no es https, o un mensaje largo, rechaza todo el formulario y lo guardado queda como estaba.
	for name, form := range map[string]url.Values{
		"javascript":     {"estado": {"cambio"}, "enlace_etiqueta": {"Malo"}, "enlace_url": {"javascript:alert(1)"}},
		"http":           {"estado": {"cambio"}, "enlace_etiqueta": {"Malo"}, "enlace_url": {"http://ana.example"}},
		"largo":          {"estado": {strings.Repeat("a", 81)}},
		"cinco más":      {"enlace_etiqueta": {"1", "2", "3", "4", "5", "6"}, "enlace_url": {"https://a.example", "https://b.example", "https://c.example", "https://d.example", "https://e.example", "https://f.example"}},
		"sin etiqueta":   {"enlace_url": {"https://a.example"}},
		"disponibilidad": {"disponibilidad": {"ausente"}},
	} {
		expect(t, e.cpost(t, "/u/ana/presentacion", form), 422, "tus cambios siguen en el formulario")
		pb := body(anon.get(t, "/u/ana"))
		if !strings.Contains(pb, "revisando propuestas") || !strings.Contains(pb, "https://ana.example/web") || strings.Contains(pb, "javascript:") || strings.Contains(pb, "Malo") {
			t.Errorf("%s: un formulario rechazado no cambia el perfil: %.500s", name, pb)
		}
	}

	// Vaciar el formulario borra estado y enlaces.
	expect(t, e.cpost(t, "/u/ana/presentacion", url.Values{}), 303)
	pb := body(anon.get(t, "/u/ana"))
	if strings.Contains(pb, "revisando propuestas") || strings.Contains(pb, "nofollow noopener me") {
		t.Errorf("estado y enlaces vacíos no se muestran: %.500s", pb)
	}

	// Otra persona no edita el estado de Ana.
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	if w := other.cpost(t, "/u/ana/presentacion", url.Values{"estado": {"mío"}}); w.Code != http.StatusForbidden {
		t.Errorf("otra persona no edita el estado de Ana: %d", w.Code)
	}

	// Un agente: lo edita su responsable y la disponibilidad se rotula declarada, en su perfil y en la lista de agentes de Ana.
	ana := mustUser(t, e, "ana")
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/u/robot/ajustes", url.Values{"publico": {"on"}})
	expect(t, e.cpost(t, "/u/robot/presentacion", url.Values{"estado": {"migrando"}, "disponibilidad": {"fuera"}}), 303)
	expect(t, anon.get(t, "/u/robot"), 200, "migrando", "Fuera (declarada)")
	expect(t, anon.get(t, "/u/ana"), 200, "Fuera (declarada)")
	if w := other.cpost(t, "/u/robot/presentacion", url.Values{"estado": {"mío"}}); w.Code != http.StatusForbidden {
		t.Errorf("otra persona no edita el estado de un agente ajeno: %d", w.Code)
	}
}

func TestPerfilListasDeProyectos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	jig := publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	secreto, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	starFor(t, e, "ana", jig)
	starFor(t, e, "ana", secreto)
	anon := &env{h: e.h, q: e.q}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)

	// Sin listas: el índice dice que no hay, y quien administra ve el formulario.
	expect(t, anon.get(t, "/u/ana/listas"), 200, "No tiene listas públicas")
	expect(t, e.get(t, "/u/ana/listas"), 200, "Nueva lista", "Crear lista")

	// Crear.
	w := e.cpost(t, "/u/ana/listas", url.Values{"nombre": {"Para estudiar"}, "descripcion": {"Lo que leo"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/u/ana/listas/para-estudiar" {
		t.Fatalf("crear la lista: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Añadir dos destacados, uno público y uno privado.
	for _, p := range []store.Project{jig, secreto} {
		expect(t, e.cpost(t, "/u/ana/listas/para-estudiar/proyectos", url.Values{"proyecto": {p.ID.String()}, "accion": {"anadir"}}), 303)
	}
	// Quien mira solo ve lo que puede ver: el privado no sale ni se cuenta.
	b := expect(t, anon.get(t, "/u/ana/listas/para-estudiar"), 200, "Para estudiar", "Lo que leo", "equipo/jig")
	if strings.Contains(b, "secreto") || strings.Contains(b, "Quitar") {
		t.Errorf("un anónimo no ve el privado ni los controles: %.600s", b)
	}
	expect(t, anon.get(t, "/u/ana/listas"), 200, "Para estudiar", "1 proyecto")
	expect(t, e.get(t, "/u/ana/listas"), 200, "2 proyectos")
	expect(t, e.get(t, "/u/ana/listas/para-estudiar"), 200, "equipo/jig", "equipo/secreto", "Ordenar y quitar", "Quitar equipo/secreto de la lista", "Editar la lista", "Borrar la lista", `hx-confirm="¿Borrar la lista «Para estudiar»?`)
	expect(t, anon.get(t, "/u/ana?pestana=destacados"), 200, `href="/u/ana/listas"`, "Para estudiar")
	expect(t, anon.get(t, "/u/ana?pestana=destacados&q=jig"), 200, "Buscar entre los destacados", `href="/equipo/jig"`)
	if b := expect(t, anon.get(t, "/u/ana?pestana=destacados&q=secreto"), 200, "Ningún destacado casa"); strings.Contains(b, `href="/equipo/secreto`) {
		t.Errorf("buscar no puede sacar un destacado privado: %.600s", b)
	}

	// Solo lo que ya destacó: un proyecto sin estrella no entra.
	extra, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "sinestrella", Name: "sinestrella", JigdProject: "sinestrella", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/u/ana/listas/para-estudiar/proyectos", url.Values{"proyecto": {extra.ID.String()}, "accion": {"anadir"}}), 303)
	if strings.Contains(body(e.get(t, "/u/ana/listas/para-estudiar")), "sinestrella") {
		t.Error("un proyecto que no destacó no entra a la lista")
	}

	// Otra persona no administra las listas de Ana.
	if w := other.cpost(t, "/u/ana/listas", url.Values{"nombre": {"Mía"}}); w.Code != http.StatusForbidden {
		t.Errorf("crear en la cuenta de otra: %d", w.Code)
	}
	if w := other.cpost(t, "/u/ana/listas/para-estudiar", url.Values{"nombre": {"Mía"}}); w.Code != http.StatusForbidden {
		t.Errorf("editar la lista de otra: %d", w.Code)
	}
	if w := other.cpost(t, "/u/ana/listas/para-estudiar/borrar", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("borrar la lista de otra: %d", w.Code)
	}
	if strings.Contains(body(other.get(t, "/u/ana/listas/para-estudiar")), "Borrar la lista") {
		t.Error("quien no administra no ve los controles")
	}

	// Quitar.
	expect(t, e.cpost(t, "/u/ana/listas/para-estudiar/proyectos", url.Values{"proyecto": {secreto.ID.String()}, "accion": {"quitar"}}), 303)
	// El nombre sigue en la página: vuelve a estar entre los que se pueden añadir. Lo que no puede quedar es su fila.
	b = expect(t, e.get(t, "/u/ana/listas/para-estudiar"), 200, "Quitar equipo/jig de la lista")
	if strings.Contains(b, "Quitar equipo/secreto de la lista") {
		t.Error("quitar saca el proyecto de la lista")
	}
	expect(t, e.get(t, "/u/ana/listas"), 200, "1 proyecto")

	// Privada: un 404 igual al de una lista que no existe, y no sale en el índice de otros.
	expect(t, e.cpost(t, "/u/ana/listas/para-estudiar", url.Values{"nombre": {"Para estudiar"}, "privada": {"on"}}), 303)
	if w := anon.get(t, "/u/ana/listas/para-estudiar"); w.Code != http.StatusNotFound {
		t.Errorf("lista privada para un anónimo: %d", w.Code)
	}
	if w := other.get(t, "/u/ana/listas/para-estudiar"); w.Code != http.StatusNotFound {
		t.Errorf("lista privada para otra persona: %d", w.Code)
	}
	if strings.Contains(body(anon.get(t, "/u/ana/listas")), "Para estudiar") {
		t.Error("el índice no nombra las listas privadas")
	}
	expect(t, e.get(t, "/u/ana/listas"), 200, "Para estudiar", "Privada")
	if w := anon.get(t, "/u/ana/listas/no-existe"); w.Code != http.StatusNotFound {
		t.Errorf("lista inexistente: %d", w.Code)
	}

	// Un perfil oculto no enseña sus listas.
	expect(t, e.cpost(t, "/u/ana/listas/para-estudiar", url.Values{"nombre": {"Para estudiar"}}), 303) // pública otra vez
	expect(t, e.cpost(t, "/u/ana/ajustes", url.Values{"oculto": {"on"}}), 303)
	if w := anon.get(t, "/u/ana/listas"); w.Code != http.StatusNotFound {
		t.Errorf("listas de un perfil oculto: %d", w.Code)
	}
	if w := anon.get(t, "/u/ana/listas/para-estudiar"); w.Code != http.StatusNotFound {
		t.Errorf("lista de un perfil oculto: %d", w.Code)
	}
	expect(t, e.cpost(t, "/u/ana/ajustes", url.Values{}), 303)

	// Borrar la lista no borra el destacado.
	expect(t, e.cpost(t, "/u/ana/listas/para-estudiar/borrar", url.Values{}), 303)
	if w := anon.get(t, "/u/ana/listas/para-estudiar"); w.Code != http.StatusNotFound {
		t.Errorf("lista borrada: %d", w.Code)
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM stars s JOIN users u ON u.id = s.user_id WHERE u.handle = 'ana'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("los destacados siguen: %d %v", n, err)
	}
	if strings.Contains(body(anon.get(t, "/u/ana")), `href="/u/ana/listas"`) {
		t.Error("sin listas públicas, un visitante no ve la pestaña Listas")
	}
}

func TestPerfilFeedAtom(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	jig := publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	secreto, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET created_by = $1 WHERE id = ANY($2)`, ana.ID, []uuid.UUID{jig.ID, secreto.ID}); err != nil {
		t.Fatal(err)
	}
	starFor(t, e, "ana", jig)
	starFor(t, e, "ana", secreto)
	anon := &env{h: e.h, q: e.q}

	w := anon.get(t, "/u/ana.atom")
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/atom+xml") {
		t.Errorf("tipo del feed: %q", ct)
	}
	b := expect(t, w, 200, `<feed xmlns="http://www.w3.org/2005/Atom"`, "Actividad pública de Ana", "Destacó equipo/jig", "Creó equipo/jig", "http://localhost:8080/equipo/jig")
	if strings.Contains(b, "secreto") {
		t.Errorf("el feed no nombra proyectos que un anónimo no ve: %.800s", b)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Errorf("el feed público se puede guardar: %q", cc)
	}
	// Discusiones que abrió y versiones de proyectos donde es autora (la publicó o tiene lands), sin lo oculto ni lo privado.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	svc := community.New(e.pl, e.q)
	open := func(p store.Project, title string) store.Discussion {
		d, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: p, Author: ana, Category: "general", Title: title, IsMaintainer: true})
		if err != nil {
			t.Fatalf("abrir %q: %v", title, err)
		}
		return d
	}
	jigNow, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	secretoNow, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "secreto"})
	if err != nil {
		t.Fatal(err)
	}
	open(jigNow, "Ideas para el instalador")
	hidden := open(jigNow, "Hilo que se ocultó")
	open(secretoNow, "Plan reservado")
	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET hidden = true WHERE id = $1`, hidden.ID); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		project    uuid.UUID
		tag, state string
	}{{jig.ID, "v1.0", "published"}, {jig.ID, "v2.0", "draft"}, {secreto.ID, "v9.0", "published"}} {
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, published_at)
			VALUES ($1, $2, 1, $2, $3, 'ana', $4, CASE WHEN $3 = 'published' THEN now() END)`, v.project, v.tag, v.state, ana.ID); err != nil {
			t.Fatal(err)
		}
	}
	fb := expect(t, anon.get(t, "/u/ana.atom"), 200, "Ideas para el instalador", "Versión v1.0 de equipo/jig", "/equipo/jig/versiones/v1.0")
	for _, no := range []string{"Hilo que se ocultó", "Plan reservado", "v2.0", "v9.0"} {
		if strings.Contains(fb, no) {
			t.Errorf("el feed no debe nombrar %q", no)
		}
	}

	// Con sesión es el mismo feed: no depende de quién pide, así que Ana tampoco ve ahí su proyecto privado.
	if strings.Contains(body(e.get(t, "/u/ana.atom")), "secreto") {
		t.Error("el feed no cambia con la sesión")
	}

	// Con la etiqueta de lo último: 304 cuando nada cambió.
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/u/ana.atom", nil)
	r.Header.Set("If-None-Match", anon.get(t, "/u/ana.atom").Header().Get("ETag"))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", rec.Code)
	}

	// 404 igual al del perfil: cuenta inexistente, perfil oculto y agente sin perfil público.
	if w := anon.get(t, "/u/nadie.atom"); w.Code != http.StatusNotFound {
		t.Errorf("cuenta inexistente: %d", w.Code)
	}
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	if w := anon.get(t, "/u/robot.atom"); w.Code != http.StatusNotFound || anon.get(t, "/u/robot").Code != http.StatusNotFound {
		t.Errorf("agente sin perfil público: feed %d", w.Code)
	}
	e.cpost(t, "/u/robot/ajustes", url.Values{"publico": {"on"}})
	expect(t, anon.get(t, "/u/robot.atom"), 200, "<feed")
	expect(t, e.cpost(t, "/u/ana/ajustes", url.Values{"oculto": {"on"}}), 303)
	if w := anon.get(t, "/u/ana.atom"); w.Code != anon.get(t, "/u/ana").Code || w.Code != http.StatusNotFound {
		t.Errorf("perfil oculto: feed %d", w.Code)
	}
	if strings.Contains(body(e.get(t, "/u/ana")), `href="/u/ana.atom"`) {
		t.Error("un perfil oculto no anuncia un feed que da 404")
	}
}

// Quien no puede ver un proyecto no saca de él nada en un perfil: ni actividad, ni aportes (total y por día), ni cifras o
// insignias, ni fijados, destacados o listas, ni agentes. Vale también para lo que era público y dejó de serlo, para el
// proyecto `perfil` y para una organización privada. Quien es miembro sí lo ve.
func TestPerfilNoEnsenaLoPrivado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	project := func(o store.Organization, slug, visibility string) store.Project {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: o.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	orgWith := func(slug string) store.Organization {
		o, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: o.ID, UserID: ana.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		return o
	}
	secreto := project(org, "secreto", "private")
	efimero := project(org, "efimero", "public") // fijado, destacado y en una lista; después pasa a privado
	project(orgWith("ana"), "perfil", "private")
	reservada := orgWith("zona-reservada")
	// En una organización privada solo caben proyectos privados (accounts.CheckOrgAllows).
	interno := project(reservada, "interno-reservado", "private")
	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'zona-reservada'`)

	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ana-oculto", DisplayName: "ana-oculto", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"beto", "mia"} {
		if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: mustUser(t, e, "mia").ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}

	landAt(t, e, jig, 1, "ana", "", "tarea-publica", time.Hour)
	landAt(t, e, secreto, 1, "ana", "", "tarea-reservada", 72*time.Hour)
	landAt(t, e, secreto, 2, "ana-oculto", "", "tarea-del-agente", time.Hour)
	landAt(t, e, interno, 1, "ana", "", "tarea-interna", time.Hour)
	// Resuelto por ana: abrir no cuenta en el calendario, cerrar como resuelto sí.
	e.sql(t, `INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name, state, close_reason, closed_by, closed_at)
		SELECT p.id, 1, 'fuga-en-issue', 'user', u.id, u.handle, 'closed', 'resolved', u.handle, now() FROM projects p, users u WHERE p.slug = 'secreto' AND u.handle = 'ana'`)
	for i, p := range []store.Project{jig, secreto, interno} {
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO reputation_marks (user_id, kind, weight, project_id, ref) VALUES ($1, 'propuesta-unida', 5, $2, $3)`,
			ana.ID, p.ID, strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	e.sql(t, `INSERT INTO profile_pins (owner_user_id, project_id, position) SELECT u.id, p.id, 0 FROM users u, projects p WHERE u.handle = 'ana' AND p.slug = 'efimero'`)
	starFor(t, e, "ana", secreto)
	starFor(t, e, "ana", efimero)
	e.sql(t, `INSERT INTO project_lists (user_id, slug, name) SELECT id, 'vistos', 'Vistos' FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO project_list_items (list_id, project_id) SELECT l.id, p.id FROM project_lists l, projects p WHERE l.slug = 'vistos' AND p.slug IN ('efimero', 'secreto')`)

	other := &env{h: e.h, q: e.q}
	other.cookie = e.loginAs(t, "beto")
	member := &env{h: e.h, q: e.q}
	member.cookie = e.loginAs(t, "mia")
	anon := &env{h: e.h, q: e.q}

	// Mientras es público, el fijado y el destacado se ven.
	expect(t, anon.get(t, "/u/ana"), 200, "efimero")
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'efimero'`)

	old := time.Now().UTC().Add(-72 * time.Hour)
	meses := []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	oldDay := "1 cambio · " + strconv.Itoa(old.Day()) + " de " + meses[old.Month()-1] + " de " + strconv.Itoa(old.Year())
	paths := []string{"/u/ana", "/u/ana?pestana=proyectos", "/u/ana?pestana=destacados", "/u/ana/listas", "/u/ana/listas/vistos"}
	leaks := []string{"secreto", "efimero", "interno-reservado", "zona-reservada", "tarea-reservada", "tarea-del-agente", "tarea-interna",
		"fuga-en-issue", "ana-oculto", "ana/perfil", oldDay}
	for who, v := range map[string]*env{"anónimo": anon, "otra persona": other} {
		for _, path := range paths {
			b := body(v.get(t, path))
			for _, leak := range leaks {
				if strings.Contains(b, leak) {
					t.Errorf("%s ve «%s» en %s", who, leak, path)
				}
			}
		}
		expect(t, v.get(t, "/u/ana"), 200, "1 aporte en el último año", "1 cambio sigue en el tronco, de 1 entrado", "1 propuesta unida")
	}
	// Ser miembro no abre los privados (solo a los dueños); con un rol en el proyecto, sí.
	expect(t, member.get(t, "/u/ana"), 200, "1 aporte en el último año", "1 propuesta unida")
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT p.org_id, p.id, u.id, 'reader' FROM projects p, users u WHERE p.slug = 'secreto' AND u.handle = 'mia'`)
	expect(t, member.get(t, "/u/ana"), 200, "4 aportes en el último año", oldDay, "2 propuestas unidas")
	if b := body(member.get(t, "/u/ana")); strings.Contains(b, "tarea-interna") || strings.Contains(b, "interno-reservado") {
		t.Error("ser miembro de una organización no enseña la otra")
	}
	expect(t, e.get(t, "/u/ana"), 200, "5 aportes en el último año", "3 propuestas unidas", "secreto")
}
