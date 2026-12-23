package accounts

// Roles propios de una organización (docs/diseno/roles-propios.md). Definirlos es de un dueño (authz.OrgRoles); ponerlos, de
// quien decide el acceso del proyecto y tiene en la mano cada permiso que el rol suma.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// maxCustomRoles es cuántos roles propios puede tener una organización.
const maxCustomRoles = 30

// CustomRoleInput es lo que define un rol propio. Base solo cuenta al crearlo.
type CustomRoleInput struct {
	Name        string
	Base        authz.Role
	Permissions []authz.Action
}

// checkCustomRole limpia el nombre y deja los permisos que de verdad suman a la base, en el orden de authz.CustomGrantable.
func checkCustomRole(name string, base authz.Role, perms []authz.Action) (string, []string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > 40 {
		return "", nil, invalid("Ponle un nombre al rol (hasta 40 caracteres).")
	}
	for _, r := range authz.Roles {
		if strings.EqualFold(name, string(r)) || strings.EqualFold(name, r.Label()) {
			return "", nil, invalid("Ese nombre es de un rol de serie: elige otro.")
		}
	}
	if !base.Valid() || base == authz.RoleOwner {
		return "", nil, invalid("La base tiene que ser Lector, Contribuidor o Mantenedor.")
	}
	for _, p := range perms {
		if !authz.IsCustomGrantable(p) {
			return "", nil, invalid("El permiso «%s» no puede ir en un rol propio.", p)
		}
	}
	var out []string
	for _, p := range authz.CustomGrantable {
		if slices.Contains(perms, p) && authz.AddsTo(base, p) {
			out = append(out, string(p))
		}
	}
	if len(out) == 0 {
		if base == authz.RoleMaintainer {
			return "", nil, invalid("Mantenedor ya tiene todo lo que un rol propio puede sumar: usa Lector o Contribuidor de base.")
		}
		return "", nil, invalid("Elige al menos un permiso que la base no tenga ya.")
	}
	return name, out, nil
}

var errCustomGone = notFound("Ese rol propio ya no existe.")

// ListCustomRoles son los roles propios de la organización, para quien es de ella.
func (s *Service) ListCustomRoles(ctx context.Context, c Caller, org store.Organization) ([]store.ListCustomRolesRow, error) {
	if err := s.must(ctx, c, authz.OrgRead, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	var out []store.ListCustomRolesRow
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		out, err = q.ListCustomRoles(ctx, org.ID)
		return err
	})
	return out, err
}

// CreateCustomRole define un rol propio.
func (s *Service) CreateCustomRole(ctx context.Context, c Caller, org store.Organization, in CustomRoleInput) (store.OrgCustomRole, error) {
	var out store.OrgCustomRole
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgRoles, res, &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	name, perms, err := checkCustomRole(in.Name, in.Base, in.Permissions)
	if err != nil {
		return out, err
	}
	can := s.allowed(c, authz.OrgRoles, res, org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		have, err := q.ListCustomRoles(ctx, org.ID)
		if err != nil {
			return err
		}
		if len(have) >= maxCustomRoles {
			return conflict("La organización ya tiene %d roles propios, que es el máximo.", maxCustomRoles)
		}
		if slices.ContainsFunc(have, func(r store.ListCustomRolesRow) bool { return strings.EqualFold(r.Name, name) }) {
			return conflict("Ya hay un rol con ese nombre.")
		}
		by := c.Actor.ID
		if out, err = q.CreateCustomRole(ctx, store.CreateCustomRoleParams{OrgID: org.ID, Name: name, BaseRole: string(in.Base), Permissions: perms, CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgRoleCreated, ResourceKind: "role", ResourceID: out.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": name, "base": in.Base, "permisos": perms}}.By(c.Actor))
	})
	return out, err
}

// UpdateCustomRole cambia el nombre y los permisos. Vale en el acto para sus titulares. La base no se cambia.
func (s *Service) UpdateCustomRole(ctx context.Context, c Caller, org store.Organization, id uuid.UUID, in CustomRoleInput) (store.OrgCustomRole, error) {
	var out store.OrgCustomRole
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgRoles, res, &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	can := s.allowed(c, authz.OrgRoles, res, org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.GetCustomRole(ctx, store.GetCustomRoleParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errCustomGone
		}
		if err != nil {
			return err
		}
		name, perms, err := checkCustomRole(in.Name, authz.Role(cur.BaseRole), in.Permissions)
		if err != nil {
			return err
		}
		have, err := q.ListCustomRoles(ctx, org.ID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(r store.ListCustomRolesRow) bool { return r.ID != id && strings.EqualFold(r.Name, name) }) {
			return conflict("Ya hay un rol con ese nombre.")
		}
		added := slices.DeleteFunc(slices.Clone(perms), func(p string) bool { return slices.Contains(cur.Permissions, p) })
		if len(added) > 0 {
			// Editar no sube a nadie por encima de quien edita: en cada proyecto donde está puesto, tiene lo que añade.
			projects, err := q.ListCustomRoleProjects(ctx, store.ListCustomRoleProjectsParams{ID: id, OrgID: org.ID})
			if err != nil {
				return err
			}
			for _, pid := range projects {
				p, err := q.GetProjectByID(ctx, pid)
				if err != nil {
					return err
				}
				if p.RestoreClosedAt.Valid || p.QuarantinedAt.Valid { // cerrado: allí nadie puede nada
					continue
				}
				if err := holdsAll(ctx, q, c.Actor, p, added); err != nil {
					return err
				}
			}
		}
		if out, err = q.UpdateCustomRole(ctx, store.UpdateCustomRoleParams{ID: id, OrgID: org.ID, Name: name, Permissions: perms}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgRoleUpdated, ResourceKind: "role", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"nombre": name, "antes": cur.Permissions, "permisos": perms}}.By(c.Actor))
	})
	return out, err
}

// DeleteCustomRole borra un rol propio: sus titulares se quedan con la base.
func (s *Service) DeleteCustomRole(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgRoles, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgRoles, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.GetCustomRole(ctx, store.GetCustomRoleParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errCustomGone
		}
		if err != nil {
			return err
		}
		if _, err := q.DeleteCustomRole(ctx, store.DeleteCustomRoleParams{ID: id, OrgID: org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgRoleDeleted, ResourceKind: "role", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"nombre": cur.Name, "base": cur.BaseRole}}.By(c.Actor))
	})
}

// holdsAll falla si actor no tiene en p alguno de esos permisos.
func holdsAll(ctx context.Context, q *store.Queries, actor authz.Actor, p store.Project, perms []string) error {
	az := authz.New(q)
	for _, perm := range perms {
		ok, err := az.Holds(ctx, actor, authz.Action(perm), authz.ProjectRes(p))
		if err != nil {
			return err
		}
		if !ok {
			return forbidden("Ese rol da permisos que no tienes en " + p.Slug + ": lo tiene que poner quien sí los tenga.")
		}
	}
	return nil
}

// customRoleFor es el rol propio de la organización del proyecto.
func (s *Service) customRoleFor(ctx context.Context, p store.Project, id uuid.UUID) (store.OrgCustomRole, error) {
	var out store.OrgCustomRole
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		out, err = q.GetCustomRole(ctx, store.GetCustomRoleParams{ID: id, OrgID: p.OrgID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, errCustomGone
	}
	return out, err
}

// checkCustomGrant vuelve a leer el rol propio, ya con el cerrojo de acceso, y comprueba que actor tiene lo que suma.
func checkCustomGrant(ctx context.Context, q *store.Queries, actor authz.Actor, p store.Project, id uuid.UUID, base authz.Role) (store.OrgCustomRole, error) {
	r, err := q.GetCustomRole(ctx, store.GetCustomRoleParams{ID: id, OrgID: p.OrgID})
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errCustomGone
	}
	if err != nil {
		return r, err
	}
	if r.BaseRole != string(base) {
		return r, conflict("El rol cambió mientras tanto. Recarga la página y vuelve a intentarlo.")
	}
	return r, holdsAll(ctx, q, actor, p, r.Permissions)
}

// AssignCustomRoleToUser pone un rol propio a una cuenta en un proyecto (until como en SetProjectUserRoleUntil).
func (s *Service) AssignCustomRoleToUser(ctx context.Context, c Caller, p store.Project, handle string, id uuid.UUID, until *time.Time) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	r, err := s.customRoleFor(ctx, p, id)
	if err != nil {
		return err
	}
	return s.setUserRole(ctx, c, p, handle, authz.Role(r.BaseRole), until, &r.ID)
}

// AssignCustomRoleToTeam pone un rol propio a un equipo en un proyecto.
func (s *Service) AssignCustomRoleToTeam(ctx context.Context, c Caller, p store.Project, team, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	r, err := s.customRoleFor(ctx, p, id)
	if err != nil {
		return err
	}
	return s.setTeamRole(ctx, c, p, team, authz.Role(r.BaseRole), &r.ID)
}
