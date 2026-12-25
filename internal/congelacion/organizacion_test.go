package congelacion_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Las peticiones de ventanas que ya acabaron no gastan el tope: nadie las ve ni las puede decidir.
func TestLasPeticionesDeVentanasAcabadasNoGastanElTope(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "escarcha", Name: "Escarcha"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "pide-escarcha", DisplayName: "pide-escarcha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-escarcha", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	window := func(ends time.Time) (id uuid.UUID) {
		if err := pool.QueryRow(ctx, `INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason) VALUES ($1, $2, $3, 'cierre') RETURNING id`,
			p.ID, now.Add(-48*time.Hour), ends).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	pending := func(window uuid.UUID) {
		if _, err := pool.Exec(ctx, `INSERT INTO freeze_passes (project_id, window_id, user_id, reason, created_at, expires_at, pending)
VALUES ($1, $2, $3, 'urgente', $4, $4, true)`, p.ID, window, u.ID, now.Add(-47*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for range congelacion.MaxPending {
		pending(window(now.Add(-time.Hour)))
	}
	s := congelacion.New(pool, authz.New(q))
	who := accounts.Caller{Actor: authz.ActorOf(u)}
	if _, err := s.RequestPass(ctx, who, p, window(now.Add(time.Hour)), "arreglo"); err != nil {
		t.Fatalf("con %d peticiones de ventanas acabadas: %v", congelacion.MaxPending, err)
	}
	for range congelacion.MaxPending - 1 {
		pending(window(now.Add(time.Hour)))
	}
	if _, err := s.RequestPass(ctx, who, p, window(now.Add(time.Hour)), "arreglo"); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("con el tope lleno de ventanas vivas: %v", err)
	}
}

// La de toda la organización se pone en cada proyecto, llega al que nace después, no se quita desde un proyecto y la quita
// entera un dueño.
func TestCongelarTodaLaOrganizacion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "glaciar", Name: "Glaciar"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(handle, role string) authz.Actor {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return authz.ActorOf(u)
	}
	owner, member := mk("duena-glaciar", "owner"), mk("mantiene-glaciar", "maintainer")
	project := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug + "-glaciar", Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	one := project("uno")
	s := congelacion.New(pool, authz.New(q))
	in := congelacion.Input{Ends: time.Now().Add(48 * time.Hour), Reason: "cierre"}
	if _, err := s.CreateOrg(ctx, accounts.Caller{Actor: member}, org, in); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("quien no es dueño: %v", err)
	}
	win, err := s.CreateOrg(ctx, accounts.Caller{Actor: owner}, org, in)
	if err != nil || win.Projects != 1 {
		t.Fatalf("crear: %v %+v", err, win)
	}
	two := project("dos")
	for range 2 {
		if err := s.CoverNew(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []store.Project{one, two} {
		list, err := s.List(ctx, p.ID)
		if err != nil || len(list) != 1 || !list[0].FromOrg || list[0].Reason != "cierre" {
			t.Fatalf("%s: %v %+v", p.Slug, err, list)
		}
		if err := s.End(ctx, accounts.Caller{Actor: owner}, p, list[0].ID); accounts.KindOf(err) != accounts.KindForbidden {
			t.Fatalf("quitar desde el proyecto: %v", err)
		}
	}
	all, err := s.ListOrg(ctx, org.ID)
	if err != nil || len(all) != 1 || all[0].ID != win.ID || all[0].Projects != 2 {
		t.Fatalf("lista: %v %+v", err, all)
	}
	if err := s.EndOrg(ctx, accounts.Caller{Actor: owner}, org, win.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CoverNew(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{one, two} {
		if list, err := s.List(ctx, p.ID); err != nil || len(list) != 0 {
			t.Fatalf("%s tras quitar: %v %+v", p.Slug, err, list)
		}
	}
}
