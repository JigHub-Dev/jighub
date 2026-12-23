package accounts_test

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// cortadaHaceRato deja un alta de 501 cortada tras la primera tanda, ya vieja para la cola. Devuelve el grupo y quién falta.
func (e *env) cortadaHaceRato(t *testing.T, ctx context.Context, p accounts.ScimPrincipal) (team, missing uuid.UUID) {
	t.Helper()
	ids := e.miembros(t, 501)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	team = e.altaCortada(t, ctx, p, ids)
	if n := e.count(t, "SELECT cardinality(pending) FROM scim_group_rest WHERE team_id = $1", team); n != 1 {
		t.Fatalf("anotados: %d", n)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE scim_group_rest SET created_at = now() - interval '1 hour'"); err != nil {
		t.Fatal(err)
	}
	return team, ids[len(ids)-1]
}

func TestScimAltaCortadaLaCompletaLaCola(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	pOtra, _, _ := e.scimPrincipal(t, e.otraOrg(t), e.admin)
	other, err := e.svc.ScimCreateGroup(ctx, pOtra, accounts.ScimGroupInput{DisplayName: ptr("Todos")})
	if err != nil {
		t.Fatal(err)
	}
	half, _ := e.cortadaHaceRato(t, ctx, p)

	n, err := e.svc.CompleteScimGroups(ctx)
	if err != nil || n != 1 {
		t.Fatalf("completar: %d %v", n, err)
	}
	if got := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", half); got != 501 {
		t.Fatalf("miembros: %d", got)
	}
	if got := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", other.ID); got != 0 {
		t.Fatalf("la otra organización cambió: %d", got)
	}
	if got := e.count(t, "SELECT count(*) FROM scim_group_rest"); got != 0 {
		t.Fatalf("sigue anotado: %d", got)
	}
	// El proveedor no llegó a recibir el id: repetir el alta todavía adopta el grupo.
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Todos")})
	if err != nil || g.ID != half {
		t.Fatalf("repetir: %v %v", g.ID, err)
	}
}

// Lo que el proveedor quita antes de que pase la cola no vuelve.
func TestScimCompletarNoDevuelveAQuienSeQuito(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	half, missing := e.cortadaHaceRato(t, ctx, p)
	if _, err := e.svc.ScimUpdateGroup(ctx, p, half, accounts.ScimGroupInput{Remove: []uuid.UUID{missing}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CompleteScimGroups(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2", half, missing); got != 0 {
		t.Fatal("volvió quien el proveedor quitó")
	}
}

func TestScimCompletarSinTokenVivoNoMeteANadie(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	half, _ := e.cortadaHaceRato(t, ctx, p)
	if err := e.svc.RevokeScimToken(ctx, e.caller(e.owner), e.org, p.TokenID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CompleteScimGroups(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", half); got != 500 {
		t.Fatalf("miembros: %d", got)
	}
	if got := e.count(t, "SELECT count(*) FROM scim_group_rest"); got != 0 {
		t.Fatalf("sigue anotado: %d", got)
	}
}
