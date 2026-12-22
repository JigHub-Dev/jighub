package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

type paletaResp struct {
	G []struct {
		K string `json:"k"`
		N []struct {
			T string `json:"t"`
			S string `json:"s"`
			H string `json:"h"`
		} `json:"n"`
	} `json:"g"`
	Vis  []string `json:"vis"`
	Nota string   `json:"nota"`
}

// hrefs son las direcciones de las opciones, sin la de «Buscar texto exacto».
func (p paletaResp) hrefs() []string {
	var out []string
	for _, g := range p.G {
		if g.K == "texto" {
			continue
		}
		for _, n := range g.N {
			out = append(out, n.H)
		}
	}
	return out
}

func paleta(t *testing.T, e *env, q, en, rec string) paletaResp {
	t.Helper()
	w := e.get(t, "/paleta?"+url.Values{"q": {q}, "en": {en}, "rec": {rec}}.Encode())
	var out paletaResp
	if err := json.Unmarshal([]byte(body(w)), &out); err != nil || w.Code != 200 {
		t.Fatalf("paleta %q: %d %v", q, w.Code, err)
	}
	return out
}

// seedPaleta crea un proyecto público y uno privado de una organización que no se ve, cada uno con un issue #7, un @3 y un
// archivo, y tres cuentas: una visible, una con el perfil oculto y un agente sin perfil público.
func seedPaleta(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := e.pool(t).Exec(ctx, sql, args...)
		check(err)
	}
	abierta, err := e.q.GetOrgBySlug(ctx, "equipo")
	check(err)
	oculta, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true})
	check(err)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	check(err)
	check(e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: oculta.ID, UserID: ana.ID, Role: "owner"}))
	for _, c := range []struct {
		org              store.Organization
		slug, visibility string
	}{{abierta, "qx-vitrina", "public"}, {oculta, "qx-secreto", "private"}} {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: c.org.ID, Slug: c.slug, Name: c.slug, JigdProject: c.slug, Visibility: c.visibility})
		check(err)
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 7, $2, 'user', 'ana')`, p.ID, "Zafiro roto en "+c.slug)
		exec(`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, 3, 2, 'land', 'bot', $2, 't', 'f', 1, false, now())`, p.ID, "Pulir zafiro de "+c.slug)
		exec(`INSERT INTO path_touch (project_id, path, tx, op) VALUES ($1, $2, 3, 'add')`, p.ID, "src/zafiro_"+c.slug+".go")
		exec(`INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, 3, 3)`, p.ID)
	}
	_, err = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "zafira", DisplayName: "Zafira Gómez"})
	check(err)
	hidden, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "zafiro-oculto", DisplayName: "Oculto"})
	check(err)
	exec(`UPDATE users SET profile_hidden = true WHERE id = $1`, hidden.ID)
	_, err = e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "zafiro-bot", DisplayName: "Bot", ResponsibleOrgID: &oculta.ID})
	check(err)
}

func TestPaletaPermisos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	seedPaleta(t, e)
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	stranger := &env{h: e.h, q: e.q, pl: e.pl}
	stranger.sessionFor(t, outsider.ID)
	queries := []string{"", "zafiro", "qx", "7", "#7", "@3", "@zafiro", "qx-secreto#7", "qx-oculta/qx-secreto@3", "qx-secreto/zafiro", "src/zafiro"}
	for name, who := range map[string]*env{"sin sesión": anon, "sin permiso": stranger} {
		for _, q := range queries {
			for _, en := range []string{"", "qx-oculta/qx-secreto"} {
				r := paleta(t, who, q, en, "/qx-oculta/qx-secreto,/u/zafiro-oculto,/u/zafiro-bot")
				b, _ := json.Marshal(r)
				for _, secret := range []string{"qx-secreto#", "Zafiro roto en qx-secreto", "zafiro de qx-secreto", "zafiro_qx-secreto", "zafiro-oculto", "zafiro-bot", "/qx-oculta"} {
					if strings.Contains(strings.ReplaceAll(string(b), "No hay ningún proyecto «qx-secreto»", ""), secret) {
						t.Errorf("%s q=%q en=%q: deja ver %q: %s", name, q, en, secret, b)
					}
				}
				if len(r.Vis) != 0 {
					t.Errorf("%s q=%q: confirma lo reciente que no se ve: %v", name, q, r.Vis)
				}
			}
		}
		// lo público sí
		got := strings.Join(paleta(t, who, "zafir", "", "").hrefs(), " ")
		mustContain(t, name+": lo público", got, "/equipo/qx-vitrina/issues/7", "/equipo/qx-vitrina/cambio/3", "/equipo/qx-vitrina/archivo/src/zafiro_qx-vitrina.go", "/u/zafira")
	}
}

func TestPaletaAtajos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	seedPaleta(t, e)
	first := func(q, en string) string {
		t.Helper()
		h := paleta(t, e, q, en, "").hrefs()
		if len(h) == 0 {
			t.Fatalf("%q en %q: sin resultados", q, en)
		}
		return h[0]
	}
	for _, c := range []struct{ q, en, want string }{
		{"qx-secreto#7", "", "/qx-oculta/qx-secreto/issues/7"},
		{"#7", "equipo/qx-vitrina", "/equipo/qx-vitrina/issues/7"},
		{"@3", "equipo/qx-vitrina", "/equipo/qx-vitrina/cambio/3"},
		{"qx-vitrina@3", "", "/equipo/qx-vitrina/cambio/3"},
		{"qx-secr", "equipo/qx-vitrina", "/qx-oculta/qx-secreto/"},
		{"@zafira", "", "/u/zafira"},
		{"Zafira", "", "/u/zafira"},
		{"src/zafiro_qx-vitrina.go", "equipo/qx-vitrina", "/equipo/qx-vitrina/archivo/src/zafiro_qx-vitrina.go"},
		{"qx-secreto/zafiro", "", "/qx-oculta/qx-secreto/archivo/src/zafiro_qx-secreto.go"},
	} {
		if got := first(c.q, c.en); got != c.want {
			t.Errorf("%q en %q: %s, se esperaba %s", c.q, c.en, got, c.want)
		}
	}
	// fuera de un proyecto, un número lleva a todos los que lo tienen
	mustContain(t, "#7", strings.Join(paleta(t, e, "#7", "", "").hrefs(), " "), "/equipo/qx-vitrina/issues/7", "/qx-oculta/qx-secreto/issues/7")
	// lo visitado hace poco decide el orden entre iguales y se confirma
	r := paleta(t, e, "#7", "", "/qx-oculta/qx-secreto,/equipo/no-existe")
	if len(r.Vis) != 1 || r.Vis[0] != "/qx-oculta/qx-secreto" {
		t.Errorf("vis: %v", r.Vis)
	}
	if n := paleta(t, e, "@99", "equipo/qx-vitrina", "").Nota; !strings.Contains(n, "@99 todavía no existe") {
		t.Errorf("nota: %q", n)
	}
}

// passkeys.js e issues.js se descargan aparte (presupuesto de JS): toda página con su formulario necesita el mapa de islas,
// o entrar con passkey dejaría de funcionar.
func TestGuionesPorPagina(t *testing.T) {
	e := newEnv(t)
	mustContain(t, "/registro", body(e.get(t, "/registro")), `data-passkey="registro"`, "jighub-islas", "passkeys-")
}

// Dos proyectos con el mismo nombre en organizaciones distintas se distinguen en la paleta.
func TestPaletaNombraLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for id, jigdName := range map[uuid.UUID]string{equipo.ID: "app-a", otra.ID: "app-b"} {
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: id, Slug: "app", Name: "app", JigdProject: jigdName, Visibility: "private"}); err != nil {
			t.Fatal(err)
		}
	}
	var titles []string
	for _, g := range paleta(t, e, "app", "", "").G {
		if g.K == "proyectos" {
			for _, n := range g.N {
				titles = append(titles, n.T)
			}
		}
	}
	mustContain(t, "paleta", strings.Join(titles, " "), "equipo/app", "otra/app")
}
