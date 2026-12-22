package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestReglasDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	public, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "abierto", "Abierto", "", "abierto", authz.VisPublic)
	if err != nil {
		t.Fatal(err)
	}
	strict := accounts.OrgRulesInput{MaxVisibility: authz.VisInternal, RequireReview: true, MaxTokenDays: 7}

	// Solo una persona dueña, nunca con un token.
	wantKind(t, e.svc.SetOrgRules(ctx, e.caller(e.maint), e.org, strict), accounts.KindForbidden, "un mantenedor no fija reglas")
	withToken := e.caller(e.owner)
	withToken.Actor = withToken.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.OrgRead: true, authz.ProjectAccess: true}})
	wantKind(t, e.svc.SetOrgRules(ctx, withToken, e.org, strict), accounts.KindForbidden, "un token tampoco")
	wantKind(t, e.svc.SetOrgRules(ctx, e.caller(e.owner), e.org, accounts.OrgRulesInput{MaxVisibility: authz.VisPublic, MaxTokenDays: 91}), accounts.KindInvalid, "el tope pasa de 90")
	if err := e.svc.SetOrgRules(ctx, e.caller(e.owner), e.org, strict); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'org.rules.changed'"); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}

	// Lo que ya era público sigue igual y se lista; lo nuevo no nace público.
	rep, err := e.svc.OrgRuleReport(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Projects) != 1 || rep.Projects[0].Slug != public.Slug {
		t.Fatalf("lo que no cumple: %+v", rep.Projects)
	}
	_, err = e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "otro", "Otro", "", "otro", authz.VisPublic)
	wantKind(t, err, accounts.KindInvalid, "no nace más abierto que el tope")
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, public.ID); err != nil {
		t.Fatal("cerrar siempre se puede:", err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE id = $1`, public.ID); err == nil {
		t.Fatal("la base no deja volver a abrirlo")
	}

	// Un proyecto solo endurece.
	wantKind(t, e.svc.SetProjectRules(ctx, e.caller(e.owner), e.proj, accounts.ProjectRulesInput{MaxTokenDays: 30}), accounts.KindInvalid, "no puede pedir más días que la organización")
	if err := e.svc.SetProjectRules(ctx, e.caller(e.owner), e.proj, accounts.ProjectRulesInput{MaxTokenDays: 3}); err != nil {
		t.Fatal(err)
	}
	if need, err := accounts.ReviewRequired(ctx, e.q, e.proj.JigdProject); err != nil || !need {
		t.Fatalf("la revisión de la organización no se apaga desde el proyecto: %v %v", need, err)
	}

	// Un token nacido después de la regla y más largo que el tope no sirve; uno corto o anterior, sí.
	az := authz.New(e.q)
	now := time.Now()
	can := func(born, expires time.Time, p store.Project) bool {
		scope := authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}, Born: born, Expires: expires}
		return az.Can(ctx, authz.ActorOf(e.owner).WithToken(scope), authz.ProjectRead, authz.ProjectRes(p))
	}
	if can(now, now.Add(30*24*time.Hour), e.proj) {
		t.Fatal("30 días no caben en 7")
	}
	if can(now, now.Add(5*24*time.Hour), e.proj) {
		t.Fatal("5 días no caben en los 3 del proyecto")
	}
	if !can(now, now.Add(2*24*time.Hour), e.proj) {
		t.Fatal("2 días sí")
	}
	if !can(now.Add(-time.Hour), now.Add(30*24*time.Hour), e.proj) {
		t.Fatal("el emitido antes de la regla vale hasta su fecha")
	}
}

// Acortar el tope no devuelve el plazo de gracia; «Revocar» revoca del todo lo que solo sirve aquí y corta aquí el resto.
func TestRevocarLoQueNoCumple(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	token := func(name string, projects []uuid.UUID) (id uuid.UUID, born, expires time.Time) {
		if err := e.pool.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, project_ids, created_at, expires_at)
			VALUES ($1, $2, $2, convert_to($2, 'UTF8'), '{project.read}', $3, now() - interval '1 hour', now() + interval '30 days')
			RETURNING id, created_at, expires_at`, e.maint.ID, name, projects).Scan(&id, &born, &expires); err != nil {
			t.Fatal(err)
		}
		return
	}
	onlyHere, _, _ := token("solo-aqui", []uuid.UUID{e.proj.ID})
	anywhere, born, expires := token("en-todas-partes", nil)

	rules := func(days int) {
		if err := e.svc.SetOrgRules(ctx, e.caller(e.owner), e.org, accounts.OrgRulesInput{MaxVisibility: authz.VisPublic, MaxTokenDays: days}); err != nil {
			t.Fatal(err)
		}
	}
	rules(14)
	var first, then time.Time
	since := func(to *time.Time) {
		if err := e.pool.QueryRow(ctx, `SELECT tokens_since FROM org_rules WHERE org_id = $1`, e.org.ID).Scan(to); err != nil {
			t.Fatal(err)
		}
	}
	since(&first)
	rules(7)
	since(&then)
	if !first.Equal(then) {
		t.Fatal("acortar el tope no mueve desde cuándo rige")
	}
	pending := func() int {
		rep, err := e.svc.OrgRuleReport(ctx, e.caller(e.owner), e.org)
		if err != nil {
			t.Fatal(err)
		}
		return rep.Pending()
	}
	if n := pending(); n != 2 {
		t.Fatalf("siguen sirviendo los dos: %d", n)
	}

	_, err := e.svc.CutOrgTokens(ctx, e.caller(e.maint), e.org)
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no revoca")
	res, err := e.svc.CutOrgTokens(ctx, e.caller(e.owner), e.org)
	if err != nil || res.Tokens != 1 {
		t.Fatalf("revocar: %+v %v", res, err)
	}
	if n := e.count(t, "SELECT count(*) FROM api_tokens WHERE revoked_at IS NOT NULL AND id = '"+onlyHere.String()+"'"); n != 1 {
		t.Fatal("el que solo sirve aquí se revoca")
	}
	if n := e.count(t, "SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND id = '"+anywhere.String()+"'"); n != 1 {
		t.Fatal("el que sirve fuera no se revoca")
	}
	scope := authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}, Born: born, Expires: expires}
	if authz.New(e.q).Can(ctx, authz.ActorOf(e.maint).WithToken(scope), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("pero aquí deja de servir")
	}
	if n := pending(); n != 0 {
		t.Fatalf("no queda nada: %d", n)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action IN ('org.rules.tokens_cut', 'token.revoked')"); n != 2 {
		t.Fatalf("auditoría: %d", n)
	}
}
