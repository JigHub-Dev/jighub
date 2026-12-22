package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// Lo del directorio nunca se rechaza ni se renombra (D56): se acepta tal cual, con su baja de miembros, y queda señalado.
func TestScimNombresQueImitan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	const cyrillic, mixed = "\u0441\u043e\u0441\u043e ✅", "\u0410na" // «coco» entero en cirílico y «Ana» con la A cirílica
	name := func(id uuid.UUID) (got string) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("coco@acme.test")}); err != nil {
		t.Fatal(err)
	}
	eva, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("eva@acme.test"), DisplayName: ptr(cyrillic)})
	if err != nil || name(eva.ID) != cyrillic {
		t.Fatalf("alta: %q %v", name(eva.ID), err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, eva.ID, accounts.ScimUserInput{DisplayName: ptr(mixed)}); err != nil || name(eva.ID) != mixed {
		t.Errorf("cambio: %q %v", name(eva.ID), err)
	}
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Gr\u043eup"), SetMembers: &[]uuid.UUID{eva.ID}})
	if err != nil || g.Name != "Gr\u043eup" {
		t.Fatalf("grupo: %+v %v", g, err)
	}
	after, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{DisplayName: ptr(mixed), SetMembers: &[]uuid.UUID{}})
	if err != nil || after.Name != mixed || len(after.Members) != 0 {
		t.Errorf("renombrar y sacar a alguien: %+v %v", after, err)
	}
	for _, sent := range []string{cyrillic, mixed, g.Name} {
		if accounts.Dubious(sent) == "" {
			t.Errorf("%q entra sin señalar", sent)
		}
	}
	if why := accounts.Dubious("Eva Ruiz"); why != "" {
		t.Errorf("uno corriente queda señalado: %s", why)
	}
}
