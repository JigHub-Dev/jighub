package tokens

import (
	"context"
	"errors"
	"strings"
	"unicode"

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

// JigGroup es el `group` con el que jig sabe de quién es algo: «<iss> <kind>:<id>». Es la única que arma esa cadena, y sirve
// para los dos lados que jig compara: la reclamación `group` de los tokens (Mint) y lo que `project_group` dice de cada proyecto.
// jig solo admite de 1 a 512 bytes sin caracteres de control, y que empiece por el `iss` del token y un espacio; fuera de eso
// devuelve "" (sin grupo).
func JigGroup(issuer, responsible string) string {
	if issuer == "" || responsible == "" {
		return ""
	}
	group := issuer + " " + responsibleKind(responsible) + ":" + responsible
	if len(group) > 512 || strings.ContainsFunc(group, unicode.IsControl) {
		return ""
	}
	return group
}
