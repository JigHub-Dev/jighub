package web_test

import (
	"context"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

var pageNonce = regexp.MustCompile(`nonce="[^"]*"`)

// Seguir, observar, destacar y bloquear sobre algo que no se ve responde como sobre algo que no existe: mismo código, mismo
// destino y misma página. Quien puso un vínculo mientras veía puede retirarlo.
func TestComunidadLoQueNoSeVe(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "qx-secreto", Name: "Secreto", JigdProject: "qx-secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "qx-bot", DisplayName: "Bot", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "qx-carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)

	type probe struct {
		hidden, missing string
		form            url.Values
	}
	// names cambia cada nombre oculto por el inexistente, por si la página repite la dirección.
	names := strings.NewReplacer("qx-oculta", "qx-nada", "qx-secreto", "qx-ficticio", "qx-bot", "qx-nadie", "qx-carla", "qx-nadie")
	same := func(who *env, probes ...probe) {
		t.Helper()
		for _, p := range probes {
			var h, m *httptest.ResponseRecorder
			if p.form == nil {
				h, m = who.get(t, p.hidden), who.get(t, p.missing)
			} else {
				h, m = who.cpost(t, p.hidden, p.form), who.cpost(t, p.missing, p.form)
			}
			hb, mb := names.Replace(pageNonce.ReplaceAllString(body(h), "")), pageNonce.ReplaceAllString(body(m), "")
			if h.Code != m.Code || names.Replace(h.Header().Get("Location")) != m.Header().Get("Location") || hb != mb {
				t.Errorf("%s %v: %d %q; lo inexistente: %d %q", p.hidden, p.form, h.Code, h.Header().Get("Location"), m.Code, m.Header().Get("Location"))
			}
		}
	}
	orgFollow := func(action string) probe {
		return probe{"/orgs/qx-oculta/seguir", "/orgs/qx-nada/seguir", url.Values{"accion": {action}}}
	}
	account := func(route, action string) probe {
		return probe{"/u/qx-bot/" + route, "/u/qx-nadie/" + route, url.Values{"accion": {action}}}
	}
	star := func(action string) probe {
		return probe{"/qx-oculta/qx-secreto/estrella", "/qx-nada/qx-ficticio/estrella", url.Values{"accion": {action}}}
	}
	watch := func(level string) probe {
		return probe{"/qx-oculta/qx-secreto/observar", "/qx-nada/qx-ficticio/observar", url.Values{"nivel": {level}}}
	}
	all := []probe{
		orgFollow("seguir"), orgFollow("quitar"),
		account("seguir", "seguir"), account("seguir", "quitar"), account("bloquear", "bloquear"), account("bloquear", "quitar"), account("ajustes", ""),
		star("poner"), star("quitar"), watch("todo"), watch("dejar"),
		{"/u/qx-bot", "/u/qx-nadie", nil}, {"/qx-oculta", "/qx-nada", nil},
	}
	same(e, all...)
	anon := &env{h: e.h, q: e.q}
	same(anon, orgFollow("quitar"), account("seguir", "quitar"), account("bloquear", "bloquear"), star("poner"), star("quitar"), watch("todo"), watch("dejar"))

	// Con acceso, pone vínculos; sin él, los retira.
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/qx-oculta/seguir", url.Values{"accion": {"seguir"}}), 303)
	expect(t, e.cpost(t, "/u/qx-bot/seguir", url.Values{"accion": {"seguir"}}), 303)
	expect(t, e.cpost(t, "/u/qx-carla/bloquear", url.Values{"accion": {"bloquear"}}), 303)
	expect(t, e.cpost(t, "/qx-oculta/qx-secreto/estrella", url.Values{"accion": {"poner"}}), 303)
	expect(t, e.cpost(t, "/qx-oculta/qx-secreto/observar", url.Values{"nivel": {"todo"}}), 303)
	if b := body(anon.get(t, "/u/beto?pestana=siguiendo")); strings.Contains(b, "qx-oculta") {
		t.Error("seguir una organización privada no la publica en el perfil")
	}
	if _, err := e.pool(t).Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, org.ID, beto.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: carla.ID, ProfileHidden: true}); err != nil {
		t.Fatal(err)
	}
	unblock := probe{"/u/qx-carla/bloquear", "/u/qx-nadie/bloquear", url.Values{"accion": {"quitar"}}}
	for _, p := range []probe{orgFollow("quitar"), account("seguir", "quitar"), unblock, star("quitar"), watch("dejar")} {
		if w := e.cpost(t, p.hidden, p.form); w.Code != 303 {
			t.Errorf("retirar lo propio en %s: %d", p.hidden, w.Code)
		}
	}
	if f, err := e.q.IsFollowingOrg(ctx, store.IsFollowingOrgParams{FollowerID: beto.ID, FolloweeOrgID: &org.ID}); err != nil || f {
		t.Errorf("la organización se dejó de seguir: %v %v", f, err)
	}
	if f, err := e.q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: beto.ID, FolloweeUserID: &bot.ID}); err != nil || f {
		t.Errorf("el agente se dejó de seguir: %v %v", f, err)
	}
	if st, err := e.q.IsStarred(ctx, store.IsStarredParams{UserID: beto.ID, ProjectID: secret.ID}); err != nil || st {
		t.Errorf("la estrella se quitó: %v %v", st, err)
	}
	if bl, err := e.q.ListUserBlocks(ctx, beto.ID); err != nil || len(bl) != 0 {
		t.Errorf("el bloqueo se quitó: %v %v", bl, err)
	}
	// Retirado, vuelve a ser como lo inexistente.
	same(e, orgFollow("quitar"), account("seguir", "quitar"), unblock, star("quitar"), watch("dejar"))
}
