package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Categorías, hitos abiertos, reglas de revisión y automatizaciones: se añade lo que falta, lo que ya hay no se pisa, las
// reglas no se relajan, nada señala a personas y cada cosa pide lo mismo que hacerla a mano. docs/diseno/copiar-ajustes.md.
func TestCopiarAjustesCategoriasHitosRevisionYAutomatizaciones(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	az := authz.New(f.q)
	f.a = api.New(api.Deps{Q: f.q, Authz: az, Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	iss := issues.New(f.pool, f.q, cs, l)
	prop := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(prop.Kind())
	prop.SetAccess(az)
	com := community.New(f.pool, f.q)
	auto := automations.New(f.pool, f.q, az, iss, l, boards.New(f.pool, f.q, iss, l), cs)
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: cs, Labels: l})
	f.a.SetProposals(api.ProposalTools{Props: prop})
	f.a.SetCommunity(api.CommunityTools{Com: com, Pool: f.pool})
	f.a.SetAutomations(api.AutomationTools{Automations: auto})

	dest, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "destino", Name: "destino", JigdProject: "destino", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: dest.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{f.priv, dest} {
		if _, err := f.pool.Exec(ctx, "UPDATE projects SET discussions_on = true, issues_off = false WHERE id = $1", p.ID); err != nil {
			t.Fatal(err)
		}
	}
	at := func(p store.Project) conv.Project {
		return conv.Project{ID: p.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: p.Slug}
	}
	ana := conv.User(f.ana.ID, f.ana.Handle)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// El origen.
	_, err = l.Create(ctx, at(f.priv), false, labels.Input{Name: "pagos", Color: "dc2626"})
	must(err)
	_, err = com.CreateCategory(ctx, f.priv.ID, "Soporte", "Ayuda", community.CatGeneral)
	must(err)
	_, err = iss.CreateMilestone(ctx, at(f.priv), ana, issues.MilestoneInput{Title: "v1", Due: "2000-01-01"})
	must(err)
	_, err = iss.CreateMilestone(ctx, at(f.priv), ana, issues.MilestoneInput{Title: "v2", Due: "2999-01-01"})
	must(err)
	must(prop.SaveReviewSettings(ctx, f.priv, f.ana, proposals.ReviewSettings{Required: true, MinApprovals: 2}))
	must(prop.SaveStaleSettings(ctx, f.priv, proposals.StaleSettings{Enabled: false, Days: 30, CloseDays: 14}))
	_, err = auto.Create(ctx, authz.ActorOf(f.ana), at(f.priv), automations.Input{Trigger: automations.TriggerOpened, Action: automations.ActionLabel, AddLabel: "pagos"})
	must(err)
	_, err = auto.Create(ctx, authz.ActorOf(f.ana), at(f.priv), automations.Input{Trigger: automations.TriggerOpened, Action: automations.ActionAssign, Assignee: "ana"})
	must(err)
	// El destino ya tiene un hito con el mismo título y una regla más estricta.
	_, err = iss.CreateMilestone(ctx, at(dest), ana, issues.MilestoneInput{Title: "v2", Description: "aquí"})
	must(err)
	must(prop.SaveReviewSettings(ctx, dest, f.ana, proposals.ReviewSettings{DismissOnPush: true}))

	count := func(query string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, query, dest.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const (
		url        = "/api/v1/orgs/acme/settings-copy"
		all        = `["labels","categories","milestones","reviews","automations"]`
		categories = "SELECT count(*) FROM discussion_categories WHERE project_id = $1"
		milestones = "SELECT count(*) FROM milestones WHERE project_id = $1"
		rules      = "SELECT count(*) FROM automation_rules WHERE project_id = $1"
		reviewed   = "SELECT count(*) FROM proposal_settings WHERE project_id = $1 AND review_required AND review_min = 2 AND review_dismiss_on_push AND NOT stale_enabled"
	)
	body := func(kinds string, dry bool) string {
		return fmt.Sprintf(`{"source":"cerrado","projects":["destino"],"settings":%s,"dry_run":%t}`, kinds, dry)
	}
	one := func(token, request string) (map[string]any, string) {
		t.Helper()
		code, obj, _ := f.send("POST", url, token, request)
		list, _ := obj["results"].([]any)
		if code != 200 || len(list) != 1 {
			t.Fatalf("copia: %d %v", code, obj)
		}
		return list[0].(map[string]any), fmt.Sprint(obj)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.ProjectLand}
	tok := f.token(t, f.ana, f.ana, perms...)

	// Ensayo: lo dice todo y no escribe nada, ni las categorías de fábrica.
	res, got := one(tok, body(all, true))
	for _, want := range []string{"«Soporte»: nueva", "sin fecha: la del origen ya pasó", "se queda como está", "se pide visto bueno", "de 1 a 2", "no se relaja", "no se cierran solas", "ponerle la etiqueta «pagos»", "asignan personas", "setting:milestones"} {
		if !strings.Contains(got, want) {
			t.Errorf("ensayo sin %q: %v", want, got)
		}
	}
	if count(categories) != 0 || count(milestones) != 1 || count(rules) != 0 || count(reviewed) != 0 {
		t.Fatalf("el ensayo cambió algo: %v", res)
	}

	// Sin project.land no se crean hitos.
	res, got = one(f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings), body(`["milestones"]`, false))
	if !strings.Contains(got, "project.land") || count(milestones) != 1 {
		t.Fatalf("hitos sin permiso: %v", res)
	}
	// Ver el origen no basta para copiar sus reglas ni sus automatizaciones: hay que administrarlo.
	beto := f.token(t, f.beto, f.beto, perms...)
	for _, kind := range []string{`["reviews"]`, `["automations"]`} {
		request := fmt.Sprintf(`{"source":"abierto","projects":["destino"],"settings":%s}`, kind)
		if code, obj, _ := f.send("POST", url, beto, request); code != 403 {
			t.Fatalf("%s sin administrar el origen: %d %v", kind, code, obj)
		}
	}
	// A un agente no se le copia lo que solo cambia una persona.
	must(f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}))
	for _, p := range []store.Project{f.priv, dest} {
		must(f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &f.bot.ID, Role: "maintainer"}))
	}
	if _, got := one(f.token(t, f.bot, f.ana, perms...), body(`["reviews"]`, true)); !strings.Contains(got, "lo pone una persona") {
		t.Fatalf("agente y el cierre sin movimiento: %v", got)
	}

	res, _ = one(tok, body(all, false))
	if failed := res["failed"].([]any); len(failed) != 0 {
		t.Fatalf("fallos al aplicar: %v", failed)
	}
	// Las de fábrica, sembradas al crear la primera, y «Soporte».
	if count(categories) != len(community.DefaultCategories)+1 || count(milestones) != 2 || count(rules) != 1 || count(reviewed) != 1 {
		t.Fatalf("aplicado: %d %d %d %d %v", count(categories), count(milestones), count(rules), count(reviewed), res)
	}
	if count("SELECT count(*) FROM milestones WHERE project_id = $1 AND title = 'v1' AND due_on IS NULL") != 1 ||
		count("SELECT count(*) FROM milestones WHERE project_id = $1 AND title = 'v2' AND description = 'aquí' AND due_on IS NULL") != 1 {
		t.Fatalf("hitos: %v", res)
	}
	// Repetirlo no cambia nada más.
	res, _ = one(tok, body(all, false))
	if len(res["changes"].([]any)) != 0 || count(rules) != 1 || count(milestones) != 2 {
		t.Fatalf("repetir: %v", res)
	}
}
