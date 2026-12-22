package tokens

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// OrgResponsible es quién responde ante jigd por las máquinas y los proyectos de una organización: «org:<id>», o la persona
// («user:<id>») si es su espacio personal. jig puede fiarse de dos máquinas de una misma organización para confirmar una
// reversión (`trust_own_org_runners`), y las de una persona no son las de una organización.
func OrgResponsible(ctx context.Context, q store.Querier, org uuid.UUID) (string, error) {
	person, err := q.GetPersonalSpaceOwner(ctx, org)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "org:" + org.String(), nil
	case err != nil:
		return "", err
	}
	return "user:" + person.String(), nil
}

// responsibleKind es la `responsible_kind` de un responsable.
func responsibleKind(responsible string) string {
	if strings.HasPrefix(responsible, "org:") {
		return "org"
	}
	return "person"
}

// JigOrg es el `org` que `project_org` espera para los proyectos de ese responsable: el mismo que jig lee en sus runners.
func JigOrg(responsible string) string { return responsibleKind(responsible) + ":" + responsible }
