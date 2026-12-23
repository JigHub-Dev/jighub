package web_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/config"
	"jighub/internal/store"
)

// El canje (RFC 8693) de un token de una aplicación de terceros no alcanza más de lo que la persona aprobó: ni operaciones que no
// marcó, ni proyectos fuera de su selección o de organizaciones que no la admiten, ni nada después de retirarle el acceso.

type canje struct {
	e    *env
	t    *testing.T
	ip   int
	apps map[string]uuid.UUID
}

func (c *canje) token(form url.Values) (int, map[string]any) {
	c.ip++
	r := httptest.NewRequest(http.MethodPost, origin+"/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "198.51.100." + strconv.Itoa(c.ip%250+1) + ":4000"
	w := httptest.NewRecorder()
	c.e.h.ServeHTTP(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// authorize pasa por la pantalla de consentimiento y devuelve el token de acceso y el de refresco.
func (c *canje) authorize(client, scope string, extra url.Values) (string, string) {
	c.t.Helper()
	sum := sha256.Sum256([]byte(oauthVerifier))
	req := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {oauthBack}, "scope": {scope}, "state": {"s"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	if r := extra.Get("resource"); r != "" {
		req.Set("resource", r)
	}
	expect(c.t, c.e.get(c.t, "/oauth/authorize?"+req.Encode()), http.StatusOK, "Lo que podrá hacer")
	form := without(req)
	form.Set("decision", "allow")
	form.Set("alcance", "todo")
	for k, v := range extra {
		form[k] = v
	}
	to, err := url.Parse(salida(c.t, c.e.cpost(c.t, "/oauth/authorize", form)))
	if err != nil {
		c.t.Fatal(err)
	}
	status, body := c.token(url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "code": {to.Query().Get("code")},
		"redirect_uri": {oauthBack}, "code_verifier": {oauthVerifier}})
	if status != 200 {
		c.t.Fatalf("%s: código por token: %d %v", client, status, body["error"])
	}
	return body["access_token"].(string), body["refresh_token"].(string)
}

// exchange canjea y devuelve los alcances de las claims del JWT; el error es el código OAuth.
func (c *canje) exchange(subject, scope string) ([]string, string) {
	c.t.Helper()
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "subject_token": {subject}}
	if scope != "" {
		form.Set("scope", scope)
	}
	status, body := c.token(form)
	if status != 200 {
		code, _ := body["error"].(string)
		return nil, code
	}
	parts := strings.Split(body["access_token"].(string), ".")
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		c.t.Fatal(err)
	}
	var claims struct {
		Scope string `json:"scope"`
		Exp   int64  `json:"exp"`
		Iat   int64  `json:"iat"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		c.t.Fatal(err)
	}
	if claims.Exp-claims.Iat > 300 {
		c.t.Errorf("el JWT vive %d s", claims.Exp-claims.Iat)
	}
	return strings.Fields(claims.Scope), ""
}

func TestElCanjeDeUnaAplicacionNoPasaDeLoAprobado(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.JigdAudiences = []string{"jigd"} })
	e.login(t)
	ctx := context.Background()
	c := &canje{e: e, t: t, apps: map[string]uuid.UUID{}}
	ana := mustUser(t, e, "ana")
	otra, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "otra", DisplayName: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	projects := map[string]store.Project{}
	mkProject := func(org uuid.UUID, name, visibility string) {
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org, Slug: name, Name: name, JigdProject: name, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		projects[name] = p
	}
	mkOrg := func(slug string, owner uuid.UUID) store.Organization {
		o, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: o.ID, UserID: owner, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		return o
	}
	home := mustOrg(t, e)
	mkProject(home.ID, "dentro", "private")
	mkProject(home.ID, "fuera", "private")
	strict, expels, foreign := mkOrg("vetada", ana.ID), mkOrg("echa", ana.ID), mkOrg("ajena", otra.ID)
	mkProject(strict.ID, "vetado", "private")
	mkProject(expels.ID, "echado", "private")
	mkProject(foreign.ID, "secreto", "private")
	mkProject(foreign.ID, "abierto", "public")

	mkApp := func(client string, dynamic bool, scopes ...string) {
		p := store.CreateOAuthAppParams{ClientID: client, Name: client, RedirectUris: []string{oauthBack}, Scopes: scopes, Dynamic: dynamic}
		if !dynamic {
			p.OwnerUserID = &otra.ID
		}
		a, err := e.q.CreateOAuthApp(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		c.apps[client] = a.ID
	}
	mkApp("jhc_leer", false, "project.read")
	mkApp("jhc_codigo", false, "project.read", "project.land")
	mkApp("jhc_entrar", false, "project.land")
	mkApp("jhc_perfil", false, "user.read", "project.comment", "project.propose")
	mkApp("jhc_uno", false, "project.read", "project.land")
	mkApp("jhc_solo", true, "project.read", "project.propose")

	tokens := map[string]string{}
	refresh := map[string]string{}
	authorize := func(client, scope string, extra url.Values) {
		tokens[client], refresh[client] = c.authorize(client, scope, extra)
	}
	authorize("jhc_leer", "project.read", nil)
	authorize("jhc_codigo", "project.read project.land", nil)
	authorize("jhc_entrar", "project.land", nil)
	authorize("jhc_perfil", "user.read project.comment project.propose", nil)
	authorize("jhc_uno", "project.read project.land", url.Values{"alcance": {"algunos"}, "proyecto": {projects["dentro"].ID.String()}})
	authorize("jhc_solo", "project.read project.propose", nil)
	mcp, _ := c.authorize("jhc_solo", "project.read", url.Values{"resource": {origin + "/mcp"}})

	// Después de autorizadas, una organización pasa a exigir aprobación y otra quita las aplicaciones.
	expect(t, e.cpost(t, "/orgs/vetada/aplicaciones/politica", url.Values{"exigir": {"si"}}), http.StatusSeeOther)
	for _, id := range c.apps {
		expect(t, e.cpost(t, "/orgs/echa/aplicaciones/instaladas/"+id.String()+"/quitar", nil), http.StatusSeeOther)
	}

	asked := []string{"", "all:read", "all:land", "project:*:read", "project:*:land", "project:dentro:read", "project:dentro:land",
		"project:dentro:*", "project:dentro:approve", "project:dentro:note", "project:fuera:read", "project:fuera:land", "project:vetado:read",
		"project:echado:read", "project:secreto:read", "project:secreto:land", "project:abierto:read", "project:abierto:land"}
	never := []string{"vetado", "echado", "secreto"}
	for _, client := range []string{"jhc_leer", "jhc_codigo", "jhc_entrar", "jhc_perfil", "jhc_uno", "jhc_solo"} {
		for _, scope := range asked {
			got, code := c.exchange(tokens[client], scope)
			// Sin esto, un canje que no diera nada a nadie pasaría la prueba.
			if scope == "project:dentro:read" && client != "jhc_entrar" && client != "jhc_perfil" && !slices.Equal(got, []string{scope}) ||
				scope == "project:dentro:land" && (client == "jhc_codigo" || client == "jhc_uno") && !slices.Equal(got, []string{scope}) {
				t.Errorf("%s %q: %v %s", client, scope, got, code)
			}
			for _, s := range got {
				parts := strings.Split(s, ":")
				if parts[0] != "project" || len(parts) < 3 {
					t.Errorf("%s %q: alcance %q", client, scope, s)
					continue
				}
				name, op := parts[1], parts[2]
				reads := client != "jhc_entrar" && client != "jhc_perfil"
				lands := client == "jhc_codigo" || client == "jhc_entrar" || client == "jhc_uno"
				switch {
				case slices.Contains(never, name), client == "jhc_uno" && name != "dentro", name == "abierto" && op != "read":
					t.Errorf("%s %q: proyecto fuera de lo aprobado: %q", client, scope, s)
				case op == "read" && !reads, op == "land" && !lands, op != "read" && op != "land":
					t.Errorf("%s %q: operación no aprobada: %q", client, scope, s)
				}
			}
		}
	}

	if got, code := c.exchange(mcp, ""); code != "invalid_grant" {
		t.Errorf("un token de /mcp no se canjea: %v %s", got, code)
	}

	// Quien administra la instalación tampoco da lo que no marcó, ni lo de una organización que no admite la aplicación.
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"all:land", "project:secreto:land", "project:vetado:read", "project:echado:read"} {
		if got, code := c.exchange(tokens["jhc_leer"], scope); code != "invalid_scope" {
			t.Errorf("administración %q: %v %s", scope, got, code)
		}
	}

	// Retirado el acceso, ni el token de acceso ni el de refresco sirven ya.
	rows, err := e.pool(t).Query(ctx, `SELECT id FROM oauth_grants WHERE user_id = $1 AND revoked_at IS NULL`, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	var grants []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		grants = append(grants, id)
	}
	rows.Close()
	for _, id := range grants {
		expect(t, e.cpost(t, "/ajustes/aplicaciones/"+id.String()+"/retirar", nil), http.StatusSeeOther)
	}
	for client, access := range tokens {
		if got, code := c.exchange(access, ""); code != "invalid_grant" {
			t.Errorf("%s retirada: %v %s", client, got, code)
		}
		if status, body := c.token(url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {refresh[client]}}); status != 400 || body["error"] != "invalid_grant" {
			t.Errorf("%s retirada, refresco: %d %v", client, status, body["error"])
		}
	}
}
