package community_test

import (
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
