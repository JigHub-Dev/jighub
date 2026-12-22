package oauthsrv_test

import (
	"testing"
	"time"

	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/oauthsrv"
)

// Renovar el token de una aplicación no apaga las reglas que creó: la regla cuelga de la autorización, no del token de acceso.
func TestRenovarElTokenMantieneLaRegla(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.ana, false, "project.read", "project.settings")
	access, refresh := e.pair(app, e.ana, "project.read project.settings", oauthsrv.Selection{All: true})
	pr, err := e.tok.Authenticate(e.ctx, access, "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	c := conv.New(e.pool, e.q)
	lab := labels.New(e.q, c)
	iss := issues.New(e.pool, e.q, c, lab)
	svc := automations.New(e.pool, e.q, e.az, iss, lab, boards.New(e.pool, e.q, iss, lab), c)
	cp := conv.Project{ID: e.proj.ID, OrgID: e.org.ID, OrgSlug: e.org.Slug, Slug: e.proj.Slug}
	r, err := svc.Create(e.ctx, pr.Actor, cp, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
	if err != nil || !r.TokenLimited() {
		t.Fatalf("crear con el token de la aplicación: %v, %v", r.TokenLimited(), err)
	}
	if status, body := e.refresh(app, refresh); status != 200 {
		t.Fatalf("refresco: %d %v", status, body)
	}
	// Dos horas después los tokens de acceso ya vencieron; queda el de refresco.
	svc.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := svc.RunDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	var on bool
	var why string
	if err := e.pool.QueryRow(e.ctx, `SELECT enabled, disabled_reason FROM automation_rules WHERE id = $1`, r.ID).Scan(&on, &why); err != nil {
		t.Fatal(err)
	}
	if !on {
		t.Fatalf("se apagó al renovar: %q", why)
	}
}
