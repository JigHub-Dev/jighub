package tokens

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

type personalSpaces struct {
	store.Querier
	of map[uuid.UUID]uuid.UUID
}

func (p personalSpaces) GetPersonalSpaceOwner(_ context.Context, org uuid.UUID) (uuid.UUID, error) {
	if person, ok := p.of[org]; ok {
		return person, nil
	}
	return uuid.Nil, pgx.ErrNoRows
}

// Las máquinas de una organización llevan `responsible_kind = org`, que es con lo que jig puede fiarse de dos de ellas; las de un
// espacio personal son de la persona, y nunca cuentan como organización.
func TestQuienRespondePorUnaOrganizacion(t *testing.T) {
	team, space, ana := uuid.New(), uuid.New(), uuid.New()
	q := personalSpaces{of: map[uuid.UUID]uuid.UUID{space: ana}}
	for name, c := range map[string]struct {
		org         uuid.UUID
		responsible string
		jigOrg      string
	}{
		"organización":     {team, "org:" + team.String(), "org:org:" + team.String()},
		"espacio personal": {space, "user:" + ana.String(), "person:user:" + ana.String()},
	} {
		got, err := OrgResponsible(context.Background(), q, c.org)
		if err != nil || got != c.responsible || JigOrg(got) != c.jigOrg {
			t.Errorf("%s: %q %q %v", name, got, JigOrg(got), err)
		}
	}
}
