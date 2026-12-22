package tokens

import (
	"context"
	"strings"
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
	const iss = "https://hub.example.com"
	for name, c := range map[string]struct {
		org         uuid.UUID
		responsible string
		group       string
	}{
		"organización":     {team, "org:" + team.String(), iss + " org:org:" + team.String()},
		"espacio personal": {space, "user:" + ana.String(), iss + " person:user:" + ana.String()},
	} {
		got, err := OrgResponsible(context.Background(), q, c.org)
		if err != nil || got != c.responsible || JigGroup(iss, got) != c.group {
			t.Errorf("%s: %q %q %v", name, got, JigGroup(iss, got), err)
		}
	}
}

// Lo que jig no admite como grupo no se manda: sin responsable, demasiado largo o con caracteres de control.
func TestGrupoQueJigNoAdmite(t *testing.T) {
	for name, c := range map[string][2]string{
		"sin emisor":       {"", "org:a"},
		"sin responsable":  {"https://hub.example.com", ""},
		"más de 512 bytes": {"https://" + strings.Repeat("a", 512), "org:a"},
		"salto de línea":   {"https://hub.example.com\n", "org:a"},
		"control en el id": {"https://hub.example.com", "org:a\x00"},
	} {
		if got := JigGroup(c[0], c[1]); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}
