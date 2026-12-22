package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// sugerencias devuelve lo insertable de una respuesta y la respuesta entera.
func sugerencias(t *testing.T, e *env, path string, q url.Values) ([]string, string) {
	t.Helper()
	w := e.get(t, path+"/autocompletar?"+q.Encode())
	b := body(w)
	var out struct {
		S []struct {
			V string `json:"v"`
		} `json:"s"`
	}
	if err := json.Unmarshal([]byte(b), &out); err != nil || w.Code != 200 {
		t.Fatalf("%s %v: %d %v %s", path, q, w.Code, err, b)
	}
	var vs []string
	for _, s := range out.S {
		vs = append(vs, s.V)
	}
	return vs, b
}

type autocompletarEnv struct {
	*env
	ids map[string]uuid.UUID
}

func (a *autocompletarEnv) como(t *testing.T, handle string) *env {
	t.Helper()
	o := &env{h: a.h, q: a.q, pl: a.pl}
	o.sessionFor(t, a.ids[handle])
	return o
}

// seedAutocompletar: un proyecto público y uno privado; ana es dueña de la organización, zoraida su miembro, zacarias, zrita y
// zenon colaboradores del público, zulema escribió en el issue 7, zadie tiene un comentario en una revisión sin enviar de la
// propuesta 8 (solo las líneas de un diff quedan pendientes) y zombi no tiene nada que ver. zrita bloqueó a ana y ana bloqueó a zenon.
func seedAutocompletar(t *testing.T) *autocompletarEnv {
	t.Helper()
	a := &autocompletarEnv{env: newEnv(t), ids: map[string]uuid.UUID{}}
	ctx := context.Background()
	a.login(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := a.pool(t).Exec(ctx, sql, args...)
		check(err)
	}
	org, err := a.q.GetOrgBySlug(ctx, "equipo")
	check(err)
	pub, err := a.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "vitrina", Name: "vitrina", JigdProject: "vitrina", Visibility: "public"})
	check(err)
	priv, err := a.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "oculto", Name: "oculto", JigdProject: "oculto", Visibility: "private"})
	check(err)
	ana, err := a.q.GetUserByHandle(ctx, "ana")
	check(err)
	a.ids["ana"] = ana.ID
	for _, h := range []string{"zoraida", "zacarias", "zrita", "zenon", "zulema", "zadie", "zombi"} {
		u, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: "Nombre de " + h})
		check(err)
		a.ids[h] = u.ID
	}
	check(a.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: a.ids["zoraida"], Role: "contributor"}))
	for _, h := range []string{"zacarias", "zrita", "zenon"} {
		exec(`INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'contributor')`, org.ID, pub.ID, a.ids[h])
	}
	exec(`UPDATE users SET profile_hidden = true WHERE id = $1`, a.ids["zulema"])
	exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 7, 'Zafiro a la vista', 'user', 'ana')`, pub.ID)
	exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 3, 'Zafiro reservado', 'user', 'ana')`, priv.ID)
	exec(`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name) VALUES ($1, 8, 'Zafiro propuesto', 0, 'user', 'ana')`, pub.ID)
	exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
		VALUES ($1, 'issue', '7', 'user', $2, 'zulema', 'hola')`, pub.ID, a.ids["zulema"])
	exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, anchor_tx, anchor_path, anchor_side, anchor_line, pending_by)
		VALUES ($1, 'proposal', '8', 'user', $2, 'zadie', 'borrador', 1, 'a.go', 'new', 1, $2)`, pub.ID, a.ids["zadie"])
	exec(`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 3, 2, 'land', 'zeta-bot', 'm', 't', 'f', 1, false, now())`, pub.ID)
	check(a.q.BlockUser(ctx, store.BlockUserParams{BlockerID: a.ids["zrita"], BlockedID: ana.ID}))
	check(a.q.BlockUser(ctx, store.BlockUserParams{BlockerID: ana.ID, BlockedID: a.ids["zenon"]}))
	return a
}

func TestAutocompletarPersonas(t *testing.T) {
	a := seedAutocompletar(t)
	q := url.Values{"s": {"@"}, "q": {"z"}, "de": {"issue"}, "n": {"7"}}
	for _, c := range []struct {
		quien   string
		salen   []string
		noSalen []string
		mirando *env
	}{
		{quien: "ana", mirando: a.env,
			salen:   []string{"@zulema", "@zoraida", "@zacarias", "@zeta-bot"},
			noSalen: []string{"@zombi", "@zadie", "@zrita", "@zenon", "@ana"}},
		// Colaboradora de fuera de la organización: los roles del proyecto sí, los miembros de la organización no.
		{quien: "zacarias", mirando: a.como(t, "zacarias"),
			salen:   []string{"@zulema", "@zrita", "@zeta-bot"},
			noSalen: []string{"@zoraida", "@zombi", "@zadie", "@zacarias"}},
		// Sin relación con un proyecto público: solo lo que la página ya enseña.
		{quien: "zombi", mirando: a.como(t, "zombi"),
			salen:   []string{"@zulema", "@zeta-bot"},
			noSalen: []string{"@zoraida", "@zacarias", "@zrita", "@zenon", "@zadie"}},
	} {
		got, raw := sugerencias(t, c.mirando, "/equipo/vitrina", q)
		for _, v := range c.salen {
			if !slices.Contains(got, v) {
				t.Errorf("%s: falta %s en %v", c.quien, v, got)
			}
		}
		for _, v := range c.noSalen {
			if slices.Contains(got, v) {
				t.Errorf("%s: sobra %s en %v", c.quien, v, got)
			}
		}
		if strings.Contains(raw, "Nombre de zulema") {
			t.Errorf("%s: enseña el nombre de un perfil oculto", c.quien)
		}
	}
	// Lo pendiente de una revisión no delata a quien lo escribe en la propuesta donde está.
	enPropuesta := url.Values{"s": {"@"}, "q": {"z"}, "de": {"proposal"}, "n": {"8"}}
	if got, _ := sugerencias(t, a.como(t, "zoraida"), "/equipo/vitrina", enPropuesta); slices.Contains(got, "@zadie") {
		t.Errorf("revisión sin enviar: %v", got)
	}
	anon := &env{h: a.h, q: a.q, pl: a.pl}
	if w := anon.get(t, "/equipo/vitrina/autocompletar?"+q.Encode()); w.Code != 401 || strings.Contains(body(w), "zulema") {
		t.Errorf("sin sesión: %d %s", w.Code, body(w))
	}
}

// Los equipos solo se ofrecen a quien es de la organización, que es quien los ve y quien avisa al nombrarlos.
func TestAutocompletarEquipos(t *testing.T) {
	a := seedAutocompletar(t)
	ctx := context.Background()
	org, err := a.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: "zocalo", Name: "Zócalo"}); err != nil {
		t.Fatal(err)
	}
	// Una sesión por persona: como() no se puede repetir con la misma.
	miembro := a.como(t, "zoraida")
	fuera := map[string]*env{"zacarias": a.como(t, "zacarias"), "zombi": a.como(t, "zombi")}
	for _, q := range []string{"zoc", "equipo/", "equipo/zo", "equipo"} {
		v := url.Values{"s": {"@"}, "q": {q}, "de": {"issue"}, "n": {"7"}}
		if got, _ := sugerencias(t, miembro, "/equipo/vitrina", v); !slices.Contains(got, "@equipo/zocalo") {
			t.Errorf("miembro con %q: %v", q, got)
		}
		// Ni el colaborador de fuera ni quien no tiene relación con el proyecto saben que el equipo existe.
		for quien, mira := range fuera {
			if _, raw := sugerencias(t, mira, "/equipo/vitrina", v); strings.Contains(raw, "zocalo") {
				t.Errorf("%s con %q: %s", quien, q, raw)
			}
		}
	}
	v := url.Values{"s": {"@"}, "q": {"otra/zo"}}
	if got, _ := sugerencias(t, a.env, "/equipo/vitrina", v); len(got) != 0 {
		t.Errorf("de otra organización no se ofrece nada: %v", got)
	}
}

func TestAutocompletarIssuesYPropuestas(t *testing.T) {
	a := seedAutocompletar(t)
	zombi := a.como(t, "zombi")
	q := url.Values{"s": {"#"}, "q": {"zafiro"}}
	got, _ := sugerencias(t, zombi, "/equipo/vitrina", q)
	if !slices.Contains(got, "#7") || !slices.Contains(got, "#8") || slices.Contains(got, "#3") {
		t.Errorf("issues y propuestas de este proyecto: %v", got)
	}
	q.Set("p", "oculto")
	got, raw := sugerencias(t, zombi, "/equipo/vitrina", q)
	if len(got) != 0 || strings.Contains(raw, "reservado") {
		t.Errorf("de un proyecto que no se lee no se cuenta nada: %s", raw)
	}
	if got, _ = sugerencias(t, a.env, "/equipo/vitrina", q); !slices.Contains(got, "oculto#3") {
		t.Errorf("quien lo lee lo ve: %v", got)
	}
	if w := zombi.get(t, "/equipo/oculto/autocompletar?s=%23&q="); w.Code != 404 || strings.Contains(body(w), "reservado") {
		t.Errorf("proyecto privado: %d", w.Code)
	}
}

// Lo que se ofrece con `#` tiene que enlazar: también el número de una propuesta.
func TestNumeroDePropuestaEnlaza(t *testing.T) {
	a := seedAutocompletar(t)
	expect(t, a.postForm(t, "/equipo/vitrina/issues/7/comentarios", url.Values{"body": {"mira #8"}}), 303)
	expect(t, a.get(t, "/equipo/vitrina/issues/7"), 200, `href="/equipo/vitrina/propuestas/8"`)
}

func TestAutocompletarTieneFreno(t *testing.T) {
	a := seedAutocompletar(t)
	for range 120 {
		sugerencias(t, a.env, "/equipo/vitrina", url.Values{"s": {"#"}, "q": {"x"}})
	}
	if w := a.get(t, "/equipo/vitrina/autocompletar?s=%23&q=x"); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("la petición 121 en un minuto: %d", w.Code)
	}
}
