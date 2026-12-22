package notify_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
)

// Lo que un token ve de los avisos: el completo, todo; el limitado a un proyecto, el de una aplicación limitada y el de una que
// la organización no aprobó, nada de fuera de su alcance, ni siquiera lo de la cuenta.
func TestAvisosSegunElToken(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	ana := users[1]
	other := uuid.New()
	scope := func(s authz.TokenScope) authz.Actor {
		s.Permissions = map[authz.Action]bool{authz.UserRead: true}
		return authz.ActorOf(ana).WithToken(s)
	}
	cases := []struct {
		name                     string
		actor                    authz.Actor
		project, account, orphan bool // el aviso del proyecto, uno de la cuenta sin proyecto y otro sin proyecto
	}{
		{"completo", scope(authz.TokenScope{}), true, true, true},
		{"de este proyecto", scope(authz.TokenScope{ProjectIDs: map[uuid.UUID]bool{p.ID: true}}), true, false, false},
		{"de otro proyecto", scope(authz.TokenScope{ProjectIDs: map[uuid.UUID]bool{other: true}}), false, false, false},
		{"OAuth limitada a la organización", scope(authz.TokenScope{OrgIDs: map[uuid.UUID]bool{org.ID: true}}), true, false, false},
		{"OAuth limitada a otra", scope(authz.TokenScope{OrgIDs: map[uuid.UUID]bool{other: true}}), false, false, false},
		{"OAuth no aprobada", scope(authz.TokenScope{DenyOrgs: map[uuid.UUID]bool{org.ID: true}}), false, false, false},
	}
	for _, c := range cases {
		r := notify.NewReader(q)
		if got := r.ShowsToToken(ctx, c.actor, string(notify.KindProposal), &p.ID, nil); got != c.project {
			t.Errorf("%s, aviso del proyecto: %v", c.name, got)
		}
		if got := r.ShowsToToken(ctx, c.actor, string(notify.KindSecurity), nil, nil); got != c.account {
			t.Errorf("%s, aviso de la cuenta: %v", c.name, got)
		}
		if got := r.ShowsToToken(ctx, c.actor, string(notify.KindStorage), nil, nil); got != c.orphan {
			t.Errorf("%s, aviso sin proyecto: %v", c.name, got)
		}
	}
}
