package web_test

// Leer junto lo que se pregunta a quien entra con ficha no cambia lo que ve: con y sin la lectura por adelantado contesta lo
// mismo, y lo que una organización corta no sale en ninguna lista.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestLeerJuntoNoCambiaLoQueVeUnaFicha(t *testing.T) {
	t.Run("una empresa", func(t *testing.T) { fichaVeIgual(t, config.ModeSingle) })
	t.Run("nube", func(t *testing.T) { fichaVeIgual(t, config.ModeCloud) })
}

func fichaVeIgual(t *testing.T, modo config.Mode) {
	ctx := context.Background()
	e := newEnv(t, func(c *config.Config) { c.Mode = modo })
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Otra organización de la que ana es dueña, con un proyecto privado, y un agente suyo que lee los dos.
	exec(`INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('ana-bot', 'Bot', 'agent', $1)`, ana.ID)
	bot := mustUser(t, e, "ana-bot")
	e.lectorDeJig(t, bot.ID)
	exec(`INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	otra, err := e.q.GetOrgBySlug(ctx, "otra")
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')`, otra.ID, ana.ID)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) VALUES ($1, 'aparte', 'aparte', 'aparte', 'private')`, otra.ID)
	aparte, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: otra.ID, Slug: "aparte"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: otra.ID, ProjectID: aparte.ID, UserID: &bot.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	crea := tokens.New(e.pl, authz.New(e.q))
	ficha := func(dueño store.User) string {
		t.Helper()
		raw, _, err := crea.Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: dueño, Name: "de " + dueño.Handle, Permissions: []authz.Action{authz.ProjectRead, authz.OrgRead}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	fichas := []struct{ quien, raw string }{{"persona", ficha(ana)}, {"agente", ficha(bot)}}

	pide := func(path, bearer string) (int, string, string) {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code, w.Body.String(), w.Header().Get("X-Jighub-SSO-Pendiente") + "|" + w.Header().Get("X-Jighub-Dos-Pasos-Pendiente")
	}
	// compara pide path sin y con la lectura por adelantado y devuelve lo contestado.
	compara := func(estado, quien, path, bearer string) (int, string) {
		t.Helper()
		db.SinAdelantar.Store(true)
		codigoAntes, antes, faltaAntes := pide(path, bearer)
		db.SinAdelantar.Store(false)
		codigo, despues, falta := pide(path, bearer)
		if codigo != codigoAntes || falta != faltaAntes || cambiaSolo.ReplaceAllString(despues, "") != cambiaSolo.ReplaceAllString(antes, "") {
			t.Errorf("%s, %s en %s: sin adelantar %d %q %s\ncon ello %d %q %s", estado, quien, path, codigoAntes, faltaAntes, antes, codigo, falta, despues)
		}
		return codigo, despues
	}
	// lista recorre una lista de proyectos, página a página, y devuelve los «organización/proyecto» que salen.
	lista := func(estado, quien, path, bearer string) []string {
		t.Helper()
		var salen []string
		for next := path; ; {
			pide(next, bearer) // lo que solo pasa la primera vez
			code, body := compara(estado, quien, next, bearer)
			var pg struct {
				Data []struct {
					Org     string `json:"org"`
					Slug    string `json:"slug"`
					Closing bool   `json:"closing_in_jig"`
				} `json:"data"`
				NextCursor *string `json:"next_cursor"`
			}
			// Solo la de la organización que exige SSO dice a sus miembros que falta autorizar el token, y nada más.
			if estado == "equipo exige SSO" && next == "/api/v1/orgs/equipo/projects" {
				var no map[string]map[string]any
				if err := json.Unmarshal([]byte(body), &no); err != nil || code != http.StatusForbidden || len(no) != 1 ||
					no["error"]["code"] != "sso_required" || len(no["error"]) != 3 || strings.Contains(body, "jig") {
					t.Errorf("%s, %s en %s: %d %s", estado, quien, next, code, body)
				}
				return salen
			}
			if code == http.StatusNotFound {
				return salen
			}
			if err := json.Unmarshal([]byte(body), &pg); code != http.StatusOK || err != nil {
				t.Fatalf("%s, %s en %s: %d %s", estado, quien, next, code, body)
			}
			for _, p := range pg.Data {
				salen = append(salen, p.Org+"/"+p.Slug)
				if cerrando := estado == "cierre sin confirmar"; p.Closing != cerrando {
					t.Errorf("%s, %s en %s: closing_in_jig de %s: %v", estado, quien, next, p.Slug, p.Closing)
				}
			}
			if pg.NextCursor == nil {
				return salen
			}
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			next = path + sep + "cursor=" + *pg.NextCursor
		}
	}
	const jig, ap = "equipo/jig", "otra/aparte"
	// estado comprueba qué proyectos ve cada ficha, por todas las listas y por su dirección.
	estado := func(nombre string, persona, agente []string) {
		t.Helper()
		for _, f := range fichas {
			want := persona
			if f.quien == "agente" {
				want = agente
			}
			for _, path := range []string{"/api/v1/projects", "/api/v1/projects?limit=1"} {
				if got := lista(nombre, f.quien, path, f.raw); !slices.Equal(got, want) {
					t.Errorf("%s, %s en %s: salen %v y tenían que salir %v", nombre, f.quien, path, got, want)
				}
			}
			for _, p := range []string{jig, ap} {
				dueña, _, _ := strings.Cut(p, "/")
				ve := slices.Contains(want, p)
				if got := lista(nombre, f.quien, "/api/v1/orgs/"+dueña+"/projects", f.raw); slices.Contains(got, p) != ve {
					t.Errorf("%s, %s: la lista de %s da %v; ve %s: %v", nombre, f.quien, dueña, got, p, ve)
				}
				for _, path := range []string{"/api/v1/projects/" + p, "/api/v1/projects/" + p + "/issues"} {
					pide(path, f.raw)
					code, body := compara(nombre, f.quien, path, f.raw)
					if ve && code != http.StatusOK || !ve && code != http.StatusForbidden && code != http.StatusNotFound {
						t.Errorf("%s, %s en %s: %d %s", nombre, f.quien, path, code, body)
					}
					if ve && nombre == "cierre sin confirmar" && !strings.HasSuffix(path, "/issues") && !strings.Contains(body, `"closing_in_jig":true`) {
						t.Errorf("%s, %s en %s: no dice que se está cerrando: %s", nombre, f.quien, path, body)
					}
				}
			}
			pide("/api/v1/projects/equipo/nada", f.raw)
			if code, _ := compara(nombre, f.quien, "/api/v1/projects/equipo/nada", f.raw); code == http.StatusOK {
				t.Errorf("%s, %s: un proyecto que no existe contesta 200", nombre, f.quien)
			}
		}
	}
	ambos, soloJig, soloAp := []string{jig, ap}, []string{jig}, []string{ap}

	exec(`DELETE FROM jig_pending_closes`) // un proyecto privado nace apuntado hasta que jig lo confirme
	estado("sin reglas", ambos, ambos)

	exec(`INSERT INTO jig_pending_closes (jigd_project) VALUES ('jig'), ('aparte')`)
	estado("cierre sin confirmar", ambos, ambos)
	exec(`DELETE FROM jig_pending_closes`)

	exec(`INSERT INTO api_token_org_cuts (token_id, org_id) SELECT id, $1 FROM api_tokens`, org.ID)
	estado("ficha cortada por equipo", soloAp, soloAp)
	exec(`DELETE FROM api_token_org_cuts`)
	exec(`INSERT INTO api_token_org_cuts (token_id, org_id) SELECT id, $1 FROM api_tokens`, otra.ID)
	estado("ficha cortada por otra", soloJig, soloJig)
	exec(`DELETE FROM api_token_org_cuts`)

	// En la nube, exigir SSO solo vale con una conexión que puso la administración de la instalación.
	exec(`INSERT INTO users (handle, display_name, is_instance_admin) VALUES ('raiz', 'Raíz', true)`)
	raiz := mustUser(t, e, "raiz")
	verificarSSO(t, e, ana.ID, org.ID, &raiz.ID)
	exec(`UPDATE organizations SET require_sso = true WHERE id = $1`, org.ID)
	estado("equipo exige SSO", soloAp, soloAp)
	// A quien no es miembro se le sigue diciendo que no está.
	exec(`INSERT INTO users (handle, display_name) VALUES ('beto', 'Beto')`)
	beto := mustUser(t, e, "beto")
	ajena, _, err := crea.Create(ctx, accounts.Caller{Actor: authz.ActorOf(beto), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: beto, Name: "de beto", Permissions: []authz.Action{authz.ProjectRead, authz.OrgRead}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/orgs/equipo/projects", "/api/v1/projects/equipo/jig"} {
		pide(path, ajena)
		if code, body := compara("equipo exige SSO", "quien no es miembro", path, ajena); code != http.StatusNotFound ||
			!strings.Contains(body, `"not_found"`) {
			t.Errorf("equipo exige SSO, quien no es miembro en %s: %d %s", path, code, body)
		}
	}
	exec(`INSERT INTO sso_token_authorizations (org_id, user_id, token_id, identity_id, connection_id)
		SELECT c.org_id, $1, t.id, i.id, c.id FROM api_tokens t, sso_connections c JOIN identities i ON i.provider = 'sso:' || c.id::text`, ana.ID)
	estado("equipo exige SSO y las fichas están autorizadas", ambos, ambos)
	exec(`DELETE FROM sso_token_authorizations`)
	exec(`UPDATE organizations SET require_sso = false WHERE id = $1`, org.ID)

	exec(`INSERT INTO org_rules (org_id, max_token_days) VALUES ($1, 1)`, org.ID)
	estado("equipo pone tope de días", soloAp, soloAp)
	exec(`DELETE FROM org_rules`)
	exec(`INSERT INTO project_rules (project_id, max_token_days) VALUES ($1, 1)`, aparte.ID)
	estado("un proyecto de otra pone tope de días", soloJig, soloJig)
	exec(`DELETE FROM project_rules`)

	exec(`INSERT INTO org_networks (org_id, cidrs) VALUES ($1, ARRAY['10.0.0.0/8'])`, org.ID)
	estado("fuera de las redes de equipo", soloAp, soloAp)
	exec(`DELETE FROM org_networks`)

	// Lo que ve el agente lo limita además lo que ve quien responde por él.
	exec(`DELETE FROM org_members WHERE org_id = $1`, otra.ID)
	estado("quien responde ya no es de otra", soloJig, soloJig)
	exec(`INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')`, otra.ID, ana.ID)
	estado("vuelve a serlo", ambos, ambos)

	// Una ficha revocada o inventada no entra (pocas rutas: cada intento cuenta contra el cupo de fichas malas).
	exec(`UPDATE api_tokens SET revoked_at = now()`)
	malas := append(fichas, struct{ quien, raw string }{"inventada", "jh_pat_" + strings.Repeat("0", 40)},
		struct{ quien, raw string }{"inventada de agente", "jh_agt_" + strings.Repeat("0", 40)})
	for _, f := range malas {
		for _, path := range []string{"/api/v1/projects", "/api/v1/orgs/equipo/projects", "/api/v1/projects/equipo/jig"} {
			if code, body := compara("ficha que no vale", f.quien, path, f.raw); code != http.StatusUnauthorized {
				t.Errorf("ficha que no vale, %s en %s: %d %s", f.quien, path, code, body)
			}
		}
	}
}
