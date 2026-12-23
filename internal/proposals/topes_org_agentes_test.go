package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Los agentes de una organización de fuera comparten el cupo de abiertas: un segundo agente no da otras tantas.
func TestCupoAbiertoDeLosAgentesDeUnaOrganizacion(t *testing.T) {
	ctx, svc, p, _, _, _, pool := newEnv(t)
	q := store.New(pool)
	other, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "fuera", Name: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	bot := func(handle string) store.User {
		t.Helper()
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleOrgID: &other.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	uno, dos := bot("fuera-uno"), bot("fuera-dos")
	// Sin la capa de comunidad el cupo es MaxOpenFallback; se reparte entre los dos.
	for i := range proposals.MaxOpenFallback {
		by := uno
		if i%2 == 1 {
			by = dos
		}
		if _, err := svc.Create(ctx, p, by, readme(by.Handle+" "+string(rune('a'+i)))); err != nil {
			t.Fatalf("la %d debía caber: %v", i+1, err)
		}
	}
	if _, err := svc.Create(ctx, p, bot("fuera-tres"), readme("de más")); !proposals.IsUserError(err) {
		t.Fatalf("un agente nuevo de la misma organización no trae cupo: %v", err)
	}
}
