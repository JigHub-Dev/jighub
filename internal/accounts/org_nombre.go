package accounts

// El nombre visible de una organización. El nombre corto (la dirección) se cambia aparte y solo en la web (renombrar.go).

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxOrgName es el largo del nombre visible de una organización.
const MaxOrgName = 100

// orgNameFits dice si un nombre visible, ya sin saltos de línea, cabe y no lleva control ni marcas de dirección (Cf).
func orgNameFits(name string) bool {
	return utf8.RuneCountInString(name) <= MaxOrgName &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func errOrgNameShape() error {
	return atField(errCon1(KindInvalid, textos.OrgGNombreVisibleLinea, MaxOrgName), badOrgName)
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
	return s.SetOrgNameWith(ctx, c, org, raw, nil)
}

// SetOrgNameWith es SetOrgName que, en la misma transacción, guarda con rest lo demás: entra todo o nada. Con el nombre de
// siempre, solo corre rest.
func (s *Service) SetOrgNameWith(ctx context.Context, c Caller, org store.Organization, raw string, rest func(context.Context, pgx.Tx) error) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgProfile, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	name, err := s.CleanOrgName(ctx, c, org, raw)
	if err != nil || (name == org.Name && rest == nil) {
		return err
	}
	can := s.allowed(c, authz.OrgProfile, res, org.ID, "org", org.Slug)
	return s.lockedTx(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if rest != nil {
			if err := rest(ctx, tx); err != nil {
				return err
			}
		}
		if name == org.Name {
			return nil
		}
		if err := q.SetOrgDisplayName(ctx, store.SetOrgDisplayNameParams{ID: org.ID, Name: name}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"nombre": name, "antes": org.Name}}.By(c.Actor))
	})
}
