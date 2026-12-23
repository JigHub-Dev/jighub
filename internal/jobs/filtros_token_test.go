package jobs

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/diferido"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un aviso encendido con un token limitado a un proyecto no cuenta lo de otros, aunque la cuenta los lea: ni al encenderlo ni en
// las pasadas. Revocado el token, el aviso se apaga. El mismo aviso encendido con una sesión sigue contando lo de la cuenta.
func TestElAvisoDeUnFiltroNoPasaDelToken(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	project := func(slug string) conv.Project {
		t.Helper()
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: slug}
	}
	user := func(handle string) store.User {
		t.Helper()
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		must(err)
		must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}))
		return u
	}
	a, b := project("a"), project("b")
	// Un proyecto de otra organización en el mismo token: el aviso de esta no lo guarda, y sigue funcionando.
	other, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	must(err)
	away, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: other.ID, Slug: "c", Name: "c", JigdProject: "c", Visibility: "private"})
	must(err)
	ana, dora, eva := user("ana"), user("dora"), user("eva")
	row, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: dora.ID, Name: "solo-a", Prefix: "solo-a", TokenHash: []byte("solo-a"),
		Permissions: []string{string(authz.ProjectRead)}, ProjectIds: []uuid.UUID{a.ID, away.ID}, CreatedBy: &dora.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(100 * time.Hour), Valid: true}})
	must(err)
	scope := diferido.ScopeOf(row)

	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	all := conv.WithReadable(ctx, func(context.Context, uuid.UUID) bool { return true })
	actor := conv.User(ana.ID, "ana")
	open := func(p conv.Project, title string) int {
		t.Helper()
		i, err := svc.Create(ctx, p, actor, issues.CreateInput{Title: title})
		must(err)
		return i.Number
	}
	waits, secret := open(a, "espera"), open(b, "bloqueador de fuera")
	must(svc.Relate(all, a, waits, actor, issues.RelBlockedBy, b, secret))

	conToken := issues.FilterUser{ID: dora.ID, Name: "dora", Token: &scope}
	conSesion := issues.FilterUser{ID: eva.ID, Name: "eva"}
	var filters []uuid.UUID
	for _, who := range []issues.FilterUser{conToken, conSesion} {
		f, err := svc.CreateFilter(ctx, a, who, issues.NewFilter{Name: "Libres", Search: "is:open bloqueado:no"})
		must(err)
		must(svc.SetFilterAlert(ctx, a, who, f.ID, true))
		filters = append(filters, f.ID)
	}
	limit, err := issues.AlertLimit(ctx, pool, filters[0], dora.ID)
	must(err)
	if limit.Kind != diferido.Personal || limit.Ref == nil || *limit.Ref != row.ID || !slices.Equal(limit.Projects, []uuid.UUID{a.ID}) {
		t.Fatalf("límite guardado: %+v", limit)
	}

	hub := notify.New(q, nil, nil)
	now := time.Now()
	pass := func() {
		t.Helper()
		now = now.Add(2 * time.Hour)
		_, err := FilterAlerts(ctx, pool, q, hub, now)
		must(err)
	}
	told := func(u uuid.UUID) []string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT title FROM notifications WHERE user_id = $1 AND kind = 'filtro' ORDER BY 1`, u)
		must(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(err)
		return out
	}
	pass()
	must(svc.Close(all, b, secret, actor, issues.Resolved, 0))
	pass()
	if got := told(dora.ID); len(got) != 0 {
		t.Errorf("el aviso del token cambió por lo que pasa en otro proyecto: %q", got)
	}
	if got := told(eva.ID); len(got) != 1 {
		t.Errorf("el aviso de la sesión: %q", got)
	}

	// Encenderlo otra vez con el token no ensancha nada; con una sesión, la persona le quita el límite.
	must(svc.SetFilterAlert(ctx, a, conToken, filters[0], true))
	must(svc.SetFilterAlert(ctx, a, issues.FilterUser{ID: eva.ID, Name: "eva", Token: nil}, filters[1], true))
	if limit, err = issues.AlertLimit(ctx, pool, filters[0], dora.ID); err != nil || limit.Kind != diferido.Personal {
		t.Fatalf("sigue limitado: %+v %v", limit, err)
	}

	_, err = pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, row.ID)
	must(err)
	open(a, "después de revocar")
	pass()
	if got := told(dora.ID); len(got) != 0 {
		t.Errorf("revocado el token, el aviso sigue: %q", got)
	}
	var left []uuid.UUID
	rows, err := pool.Query(ctx, `SELECT user_id FROM issue_filter_alerts`)
	must(err)
	left, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	must(err)
	if !slices.Equal(left, []uuid.UUID{eva.ID}) {
		t.Errorf("solo queda el de la sesión: %v", left)
	}
}

// Cambiar con un token la búsqueda de un filtro con aviso deja el aviso limitado a ese token.
func TestCambiarUnFiltroConTokenLimitaSuAviso(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "a", Name: "a", JigdProject: "a", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	dora, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: dora.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	row, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: dora.ID, Name: "t", Prefix: "t", TokenHash: []byte("t"),
		Permissions: []string{string(authz.ProjectRead)}, ProjectIds: []uuid.UUID{p.ID}, CreatedBy: &dora.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	scope := diferido.ScopeOf(row)
	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "a"}
	who := issues.FilterUser{ID: dora.ID, Name: "dora"}
	f, err := svc.CreateFilter(ctx, cp, who, issues.NewFilter{Name: "Abiertos", Search: "is:open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetFilterAlert(ctx, cp, who, f.ID, true); err != nil {
		t.Fatal(err)
	}
	who.Token = &scope
	search := "is:open bloqueado:no"
	if _, err := svc.UpdateFilter(ctx, cp, who, f.ID, issues.FilterChange{Search: &search}); err != nil {
		t.Fatal(err)
	}
	limit, err := issues.AlertLimit(ctx, pool, f.ID, dora.ID)
	if err != nil || limit.Kind != diferido.Personal || limit.Ref == nil || *limit.Ref != row.ID {
		t.Fatalf("el aviso no quedó limitado al token: %+v %v", limit, err)
	}
}
