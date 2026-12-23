package community

// Quién mantiene qué parte de un proyecto: las reglas de CODEOWNERS de la punta con sus responsables y, para quien es del
// proyecto, las personas que lo mantienen. No guarda nada ni da permisos.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/store"
)

// MaxAreas es cuántas reglas de CODEOWNERS se enseñan como mucho.
const MaxAreas = 300

// AreaOwner es un responsable: una persona (o agente) o un equipo «org/equipo», con su nombre de hoy.
type AreaOwner struct {
	User    string `json:"user"`
	Team    bool   `json:"team"`
	Profile bool   `json:"has_profile"` // quien mira puede abrir su perfil
}

// Area es una regla: lo que alcanza y a quién preguntar. Sin responsables, la regla deja esas rutas sin dueño.
type Area struct {
	Pattern string      `json:"pattern"`
	Line    int         `json:"line"`
	Owners  []AreaOwner `json:"owners"`
}

// Maintainer es una persona que mantiene el proyecto.
type Maintainer struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"`
	Profile     bool   `json:"has_profile"`
}

// ProjectAreas es quién mantiene qué.
type ProjectAreas struct {
	Tx         uint64 `json:"tx"`
	Codeowners bool   `json:"has_codeowners"`
	Unread     string `json:"unread_reason,omitempty"` // CODEOWNERS no se leyó entero: no se afirma nada de él
	// Areas van en el orden del archivo: de las que alcanzan una ruta, manda la de más abajo.
	Areas     []Area `json:"areas"`
	Truncated bool   `json:"truncated,omitempty"`
	// Maintainers solo sale para quien tiene permiso en el proyecto.
	Maintainers []Maintainer `json:"maintainers,omitempty"`
}

// AreaOwners arma ProjectAreas. file es el CODEOWNERS de @tx (nil si no existe); maintainers, los ids de quienes mantienen
// (notify.Maintainers). Quien llama ya comprobó que actor puede leer p.
func (s *Service) AreaOwners(ctx context.Context, actor authz.Actor, p store.Project, tx uint64, file *codeowners.File, maintainers []uuid.UUID) (ProjectAreas, error) {
	out := ProjectAreas{Tx: tx, Areas: []Area{}}
	if file != nil {
		out.Codeowners = true
		if file.Cut {
			out.Unread = file.CutWhy
		} else if err := s.fillAreas(ctx, actor, p, file.Rules, &out); err != nil {
			return out, err
		}
	}
	if !s.authorizer().Member(ctx, actor, authz.ProjectRes(p)) {
		return out, nil
	}
	for _, id := range maintainers {
		u, err := s.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return out, err
		}
		if u.DisabledAt.Valid || u.QuarantinedAt.Valid {
			continue
		}
		out.Maintainers = append(out.Maintainers, Maintainer{Handle: u.Handle, DisplayName: u.DisplayName, Profile: s.CanSeeProfile(ctx, actor, u)})
	}
	slices.SortFunc(out.Maintainers, func(a, b Maintainer) int {
		return strings.Compare(strings.ToLower(a.Handle), strings.ToLower(b.Handle))
	})
	return out, nil
}

func (s *Service) fillAreas(ctx context.Context, actor authz.Actor, p store.Project, rules []codeowners.Rule, out *ProjectAreas) error {
	if len(rules) > MaxAreas {
		rules, out.Truncated = rules[:MaxAreas], true
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	oldSlugs, err := antes.OrgSlugs(ctx, s.q, org.ID, org.Slug)
	if err != nil {
		return err
	}
	seen := map[string]AreaOwner{}
	for _, rule := range rules {
		area := Area{Pattern: rule.Pattern, Line: rule.Line, Owners: []AreaOwner{}}
		for _, name := range rule.Owners {
			key := strings.ToLower(name)
			o, done := seen[key]
			if !done {
				o = AreaOwner{User: name}
				if slug, team, cut := strings.Cut(name, "/"); cut {
					o.Team = true
					if slices.Contains(oldSlugs, strings.ToLower(slug)) {
						o.User = org.Slug + "/" + team
					}
				} else {
					u, err := antes.User(ctx, s.q, name)
					switch {
					case errors.Is(err, pgx.ErrNoRows):
					case err != nil:
						return err
					default:
						o.User, o.Profile = u.Handle, s.CanSeeProfile(ctx, actor, u)
					}
				}
				seen[key] = o
			}
			if !slices.ContainsFunc(area.Owners, func(x AreaOwner) bool { return strings.EqualFold(x.User, o.User) }) {
				area.Owners = append(area.Owners, o)
			}
		}
		out.Areas = append(out.Areas, area)
	}
	return nil
}
