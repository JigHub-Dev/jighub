package accounts

// El nombre visible de una organización. El nombre corto (la dirección) se cambia aparte y solo en la web (renombrar.go).

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// MaxOrgName es el largo del nombre visible de una organización.
const MaxOrgName = 100

// orgNameFits dice si un nombre visible, ya sin saltos de línea, cabe y no lleva control ni marcas de dirección (Cf).
func orgNameFits(name string) bool {
	return utf8.RuneCountInString(name) <= MaxOrgName &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func errOrgNameShape() error {
	return atField(invalid("El nombre visible va en una línea de hasta %d caracteres.", MaxOrgName), badOrgName)
}

// CleanOrgName valida un nombre visible sin guardarlo. Vacío es el nombre corto. El que ya tiene pasa siempre: guardar el
// resto de la página no obliga a cambiarlo.
func (s *Service) CleanOrgName(ctx context.Context, c Caller, org store.Organization, raw string) (string, error) {
	name := strings.Join(strings.Fields(raw), " ")
	switch {
	case name == org.Name:
		return name, nil
	case name == "":
		return org.Slug, nil
	case !orgNameFits(name):
		return "", errOrgNameShape()
	}
	if !c.Actor.Admin {
		if err := CheckAccountName(ctx, s.q, name, org.Slug); err != nil {
			return "", atField(err, badOrgName)
		}
	}
	return name, nil
}

// SetOrgName cambia el nombre visible. Lo hace un dueño con su sesión, o un token con org.profile.
func (s *Service) SetOrgName(ctx context.Context, c Caller, org store.Organization, raw string) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgProfile, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	name, err := s.CleanOrgName(ctx, c, org, raw)
	if err != nil || name == org.Name {
		return err
	}
	can := s.allowed(c, authz.OrgProfile, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if err := q.SetOrgDisplayName(ctx, store.SetOrgDisplayNameParams{ID: org.ID, Name: name}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"nombre": name, "antes": org.Name}}.By(c.Actor))
	})
}
