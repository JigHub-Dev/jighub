package community_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Los agentes de una organización de fuera comparten el cupo diario de discusiones: un agente más no trae otro cupo.
func TestCupoDeDiscusionesDeLosAgentesDeUnaOrganizacion(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "fuera", Name: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	bot := func(handle string) store.User {
		t.Helper()
		u, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleOrgID: &other.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	open := func(by store.User, title string) error {
		_, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: by, Category: "ideas", Title: title})
		return err
	}
	uno, dos := bot("fuera-uno"), bot("fuera-dos")
	most := community.QuotasFor(community.LevelNew).DiscussionsPerDay
	for i := range most {
		by := uno
		if i%2 == 1 {
			by = dos
		}
		if err := open(by, "Una idea de "+by.Handle+" "+string(rune('a'+i))); err != nil {
			t.Fatalf("la %d debía caber: %v", i+1, err)
		}
	}
	if err := open(bot("fuera-tres"), "Una idea de más"); !errors.Is(err, community.ErrQuota) {
		t.Fatalf("un agente nuevo de la misma organización no trae cupo: %v", err)
	}
}

// Lo que una persona abre en un proyecto que mantiene no gasta el cupo de los proyectos de fuera.
func TestCupoDeDiscusionesNoCuentaLoPropio(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "ajeno", Name: "ajeno", JigdProject: "ajeno", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.SetAccess(func(_ context.Context, u store.User, p store.Project) (bool, bool) {
		mine := u.ID == e.ana.ID && p.ID == e.proj.ID
		return mine, mine
	})
	open := func(p store.Project, mine bool, i int) error {
		_, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: p, Author: e.ana, Category: "ideas", Title: "Una idea " + string(rune('a'+i)), IsMaintainer: mine})
		return err
	}
	most := community.QuotasFor(community.LevelNew).DiscussionsPerDay
	for i := range most {
		if err := open(e.proj, true, i); err != nil {
			t.Fatal(err)
		}
	}
	for i := range most {
		if err := open(other, false, i); err != nil {
			t.Fatalf("la %d en el ajeno debía caber: %v", i+1, err)
		}
	}
	if err := open(other, false, most); !errors.Is(err, community.ErrQuota) {
		t.Fatalf("el cupo de fuera sigue valiendo: %v", err)
	}
}
