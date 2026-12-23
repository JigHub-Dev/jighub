package accounts_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// altaCortada deja un grupo como si el proceso hubiera muerto entre dos tandas: falla la segunda (la de la cuenta de id más
// alto) y tampoco se puede deshacer. Devuelve el id del grupo a medias.
func (e *env) altaCortada(t *testing.T, ctx context.Context, p accounts.ScimPrincipal, ids []uuid.UUID) uuid.UUID {
	t.Helper()
	exec := func(query string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION corta_alta() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'alta cortada'; END $$`)
	exec(fmt.Sprintf(`CREATE TRIGGER corta_tanda BEFORE INSERT ON team_members FOR EACH ROW WHEN (NEW.user_id = '%s') EXECUTE FUNCTION corta_alta()`, ids[len(ids)-1]))
	exec(`CREATE TRIGGER corta_borrado BEFORE DELETE ON teams FOR EACH ROW EXECUTE FUNCTION corta_alta()`)
	if _, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Todos"), SetMembers: &ids}); err == nil {
		t.Fatal("con una tanda rota el alta no puede salir bien")
	}
	exec("DROP TRIGGER corta_tanda ON team_members")
	exec("DROP TRIGGER corta_borrado ON teams")
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, "SELECT id FROM teams WHERE org_id = $1", e.org.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Repetir un alta que se cortó la completa sobre el mismo grupo, con la lista que trae la repetición. La misma alta en otra
// organización no ve ni toca ese grupo.
func TestScimAltaDeGrupoCortadaSeCompleta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	ids := e.miembros(t, 501)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	half := e.altaCortada(t, ctx, p, ids)

	pOtra, _, _ := e.scimPrincipal(t, e.otraOrg(t), e.admin)
	other, err := e.svc.ScimCreateGroup(ctx, pOtra, accounts.ScimGroupInput{DisplayName: ptr("Todos")})
	if err != nil || other.ID == half || len(other.Members) != 0 {
		t.Fatalf("en otra organización: %v %d %v", other.ID, len(other.Members), err)
	}

	rest := ids[1:]
	in := accounts.ScimGroupInput{DisplayName: ptr("Todos"), SetMembers: &rest}
	g, err := e.svc.ScimCreateGroup(ctx, p, in)
	if err != nil || g.ID != half || len(g.Members) != 500 {
		t.Fatalf("al repetir: %v (a medias %v), %d miembros, %v", g.ID, half, len(g.Members), err)
	}
	if n := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2", half, ids[0]); n != 0 {
		t.Fatal("sigue dentro quien la repetición ya no nombra")
	}
	// Terminada, repetirla vuelve a ser un conflicto.
	_, err = e.svc.ScimCreateGroup(ctx, p, in)
	wantKind(t, err, accounts.KindConflict, "alta ya terminada")
}

// Si el proveedor encontró el grupo a medias y lo cambia, ya tiene su id: un alta con ese nombre no lo retoma.
func TestScimCambiarUnGrupoCortadoLoDaPorBueno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	ids := e.miembros(t, 501)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	half := e.altaCortada(t, ctx, p, ids)
	if _, err := e.svc.ScimUpdateGroup(ctx, p, half, accounts.ScimGroupInput{Add: ids}); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Todos")})
	wantKind(t, err, accounts.KindConflict, "el proveedor ya lo tiene")
	if n := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", half); n != len(ids) {
		t.Fatalf("miembros: %d", n)
	}
}
