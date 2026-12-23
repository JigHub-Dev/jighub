package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// «Hoy» y su correo llevan los anuncios de las organizaciones solo a quien pidió ese aviso y no silenció el proyecto.
func TestHoyLlevaLosAnunciosPedidos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	e.sql(t, `INSERT INTO org_discussions (org_id, project_id) SELECT org_id, id FROM projects WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	mira := e.addUser(t, "mira", "reader", false)
	sam := e.addUser(t, "sam", "reader", false)
	for _, f := range []struct {
		user store.User
		ask  bool
	}{{luis, true}, {mira, false}, {sam, true}} {
		e.sql(t, `INSERT INTO follows (follower_id, followee_org_id, announcements) SELECT $1, org_id, $3 FROM projects WHERE id = $2`, f.user.ID, p, f.ask)
	}
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $2, 'silencio', true)`, sam.ID, p)
	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"anuncios"}, "titulo": {"Gran novedad"}, "texto": {"Texto."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}

	address := "luis@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: luis.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	if _, err := notify.SetDayFrequency(ctx, e.q, luis.ID, notify.EveryDay); err != nil {
		t.Fatal(err)
	}
	// El anuncio sale por correo por su cuenta (y solo a quien lo pidió): se envía antes para que el resumen vaya solo.
	if got := recipients(flushMail(t, e)); len(got) != 1 || got[0] != address {
		t.Errorf("correo del anuncio: %v", got)
	}
	noon := time.Now().UTC().Truncate(24 * time.Hour).Add(13 * time.Hour)
	if _, err := e.srv.DayDigestsForTest(ctx, noon); err != nil {
		t.Fatal(err)
	}
	sent := ""
	for _, m := range flushMail(t, e) {
		if m.to == address && strings.Contains(m.subject, "Hoy: ") {
			sent = m.body
		}
	}
	if !strings.Contains(sent, "Anuncios de organizaciones que sigues") || !strings.Contains(sent, "equipo/jig #1") || strings.Contains(sent, "Gran novedad") {
		t.Errorf("correo del resumen: %q", sent)
	}

	e.sessionFor(t, luis.ID)
	expect(t, e.get(t, "/hoy"), 200, "Anuncios de organizaciones que sigues", "Gran novedad")
	for _, u := range []store.User{mira, sam} {
		e.sessionFor(t, u.ID)
		if b := expect(t, e.get(t, "/hoy"), 200); strings.Contains(b, "Anuncios de organizaciones que sigues") {
			t.Errorf("%s no lo pidió o silenció el proyecto: %.900s", u.Handle, b)
		}
	}
}
