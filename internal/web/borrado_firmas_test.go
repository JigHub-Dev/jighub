package web_test

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// D111: las dos firmas son de dos cuentas de persona con su sesión. Un agente no pide ni confirma (ni el de quien pide ni el de
// otra persona), un token no sirve por ninguna ruta y quien pidió no confirma desde otra sesión.
func TestLasFirmasSonDePersonasConSuSesion(t *testing.T) {
	m := newModEnv(t, func(c *config.Config) { c.Purge = config.PurgeDelete })
	ctx := context.Background()
	dora := segundaPersona(t, m)
	ana, err := m.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	doraUser, err := m.q.GetUserByHandle(ctx, "dora")
	if err != nil {
		t.Fatal(err)
	}
	// m.agent es de ana; este es de dora, también con el rol más alto.
	bot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot-de-dora", DisplayName: "robot", ResponsibleUserID: &doraUser.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: m.proj.OrgID, UserID: bot.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	doraBot := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	doraBot.sessionFor(t, bot.ID)

	// Un título anterior, una versión anterior y un comentario retirado por moderación, todo de beto.
	const oldTitle, oldText, removedText = "zztituloviejo", "zzversionvieja", "zzretirado"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {oldTitle}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"limpio"}}), 303)
	seen := map[string]bool{}
	for _, f := range comentarioID.FindAllStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")), -1) {
		seen[f[1]] = true // lo que ya enlaza la descripción no es un comentario nuevo
	}
	comment := func(text string) string {
		t.Helper()
		expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {text}}), 303)
		for _, f := range comentarioID.FindAllStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")), -1) {
			if !seen[f[1]] {
				seen[f[1]] = true
				return f[1]
			}
		}
		t.Fatal("el issue no muestra el comentario")
		return ""
	}
	edited := comment(oldText)
	expect(t, m.other.cpost(t, "/equipo/jig/comentarios/"+edited+"/editar", url.Values{"body": {"nada"}}), 303)
	version := versionForm.FindStringSubmatch(body(m.other.get(t, "/equipo/jig/comentarios/"+edited+"/historial")))
	removed := comment(removedText)
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+removed+"/borrar", url.Values{}), 303)
	titles := body(m.owner.get(t, "/equipo/jig/issues/1/titulos"))
	cambio := regexp.MustCompile(`name="cambio" value="(\d+)"`).FindStringSubmatch(titles)
	campo := regexp.MustCompile(`name="campo" value="(\w+)"`).FindStringSubmatch(titles)
	if version == nil || cambio == nil || campo == nil {
		t.Fatal("faltan los formularios")
	}

	const purge = "/equipo/jig/ajustes/borrado/eliminar"
	type ruta struct {
		name, path string
		form       url.Values
	}
	pedidos := []ruta{
		{"versión", version[1], url.Values{"confirmar": {"si"}}},
		{"título de issue", "/equipo/jig/issues/1/titulos/borrar", url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}, "confirmar": {"si"}}},
		{"por id", purge, url.Values{"confirmar": {"si"}, "id": {removed}}},
		{"eliminar todo", purge, url.Values{"confirmar": {"si"}}},
	}
	// Las que además no admiten ni llegar: la de propuestas (la puerta va antes de buscarla) y la de descartar.
	todas := append([]ruta{
		{"título de propuesta", "/equipo/jig/propuestas/1/titulos/borrar", url.Values{"cambio": {"1"}, "campo": {"from"}, "confirmar": {"si"}}},
		{"descartar", "/equipo/jig/eliminaciones/" + uuid.NewString() + "/descartar", url.Values{}},
	}, pedidos...)

	raw, _, err := tokens.New(m.pl, authz.New(m.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "d111", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectSettings}})
	if err != nil {
		t.Fatal(err)
	}
	conToken := func(r ruta, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, origin+r.path, strings.NewReader(r.form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+raw)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		m.h.ServeHTTP(w, req)
		return w
	}
	sinAgentesNiTokens := func(when string) {
		t.Helper()
		for _, r := range todas {
			for name, who := range map[string]*env{"agente de quien pide": m.agent, "agente de otra persona": doraBot} {
				if w := who.cpost(t, r.path, r.form); w.Code != http.StatusForbidden {
					t.Errorf("%s, %s, %s: %d", when, r.name, name, w.Code)
				}
			}
			for name, cookie := range map[string]*http.Cookie{"sesión de quien pide": m.owner.cookie, "sesión de otra persona": dora.cookie} {
				if w := conToken(r, cookie); w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
					t.Errorf("%s, %s, token con %s: %d", when, r.name, name, w.Code)
				}
			}
			// El token solo no es una sesión: como mucho manda a entrar.
			if w := conToken(r, nil); w.Code < 400 && !strings.HasPrefix(w.Header().Get("Location"), "/entrar") {
				t.Errorf("%s, %s, token solo: %d %s", when, r.name, w.Code, w.Header().Get("Location"))
			}
		}
	}
	requests := func(where string) int {
		t.Helper()
		return m.owner.cuenta(t, "SELECT count(*) FROM purge_requests WHERE "+where)
	}
	intact := func(when string) {
		t.Helper()
		if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_revisions WHERE body = $1`, oldText); n != 1 {
			t.Fatalf("%s: la versión %d", when, n)
		}
		if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_comments WHERE body = $1 AND purged_at IS NULL`, removedText); n != 1 {
			t.Fatalf("%s: el comentario retirado %d", when, n)
		}
		expect(t, m.owner.get(t, "/equipo/jig/issues/1/titulos"), 200, oldTitle)
	}

	// Sin nada pedido: un agente o un token no dejan la primera firma, así que quien responde por el agente no puede usarla.
	sinAgentesNiTokens("sin pedir")
	if n := requests("true"); n != 0 {
		t.Fatalf("pidió un agente o un token: %d", n)
	}
	intact("sin pedir")

	for _, r := range pedidos[:3] {
		expect(t, m.owner.cpost(t, r.path, r.form), 303)
	}
	const open = "done_at IS NULL AND cancelled_at IS NULL AND confirmed_by IS NULL"
	if n := requests(open); n != 3 {
		t.Fatalf("pedidas: %d", n)
	}
	sinAgentesNiTokens("con lo pedido")

	// La misma persona desde otra sesión: sigue siendo la primera firma.
	const second = "prueba-otra-sesion-de-ana"
	sum := sha256.Sum256([]byte(second))
	m.owner.sql(t, `INSERT INTO sessions (token_hash, user_id, expires_at, confirmed_at, confirmed_method) VALUES ($1, $2, now() + interval '1 day', now(), 'recuperacion')`, sum[:], ana.ID)
	otra := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl, cookie: &http.Cookie{Name: auth.CookieName, Value: second}}
	for _, r := range pedidos {
		expect(t, otra.cpost(t, r.path, r.form), 303)
	}
	if n := requests(open); n != 3 {
		t.Fatalf("desde otra sesión: %d", n)
	}
	if n := requests("confirmed_by IS NOT NULL OR done_at IS NOT NULL"); n != 0 {
		t.Fatalf("se confirmó: %d", n)
	}
	intact("con lo pedido")

	// Otra cuenta de persona sí confirma, aunque fuera de la misma persona: jighub no distingue eso y se acepta.
	for _, r := range pedidos {
		expect(t, dora.cpost(t, r.path, r.form), 303)
	}
	if n := requests("confirmed_by IS NOT NULL AND done_at IS NOT NULL"); n != 3 {
		t.Fatalf("confirmadas: %d", n)
	}
}
