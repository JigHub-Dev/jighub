package accounts

// Pedir acceso a un proyecto que se ve (internal/web/ayuda/permisos.md). Lo pide una persona para sí; lo contesta quien es dueño
// del proyecto, en la web, y aceptar es dar el rol por el camino de siempre (SetProjectUserRoleUntil).

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const (
	// MaxAccessRequestsPending son las peticiones sin contestar de una persona en una organización.
	MaxAccessRequestsPending = 5
	// MaxAccessRequestsPerDay son las que puede hacer en un día, contando las retiradas y las contestadas.
	MaxAccessRequestsPerDay = 10
	// MaxAccessRequestNote son los caracteres de la nota.
	MaxAccessRequestNote = 500
)

var errAccessRequestGone = conflict("Esa petición ya no está pendiente.")

// RequestProjectAccess pide, para quien llama, un rol en un proyecto que puede ver.
func (s *Service) RequestProjectAccess(ctx context.Context, c Caller, p store.Project, role authz.Role, note string) error {
	res := authz.ProjectRes(p)
	if !s.az.Can(ctx, c.Actor, authz.ProjectRead, res) {
		return notFound("No existe ese proyecto o no tienes acceso.")
	}
	// Ganar acceso es de una persona: un agente no lo pide.
	if !c.Actor.IsHuman() || !s.az.Can(ctx, c.Actor, authz.ProjectComment, res) {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectComment, "project", p.Slug)
	}
	note = strings.TrimSpace(note)
	switch {
	case p.ArchivedAt.Valid:
		return invalid("El proyecto está archivado: no se pide acceso.")
	case !role.Valid() || role == authz.RoleOwner:
		return atField(invalid("Pide reader, contributor o maintainer; dueño lo nombra quien ya lo es."), badLinkRole)
	case utf8.RuneCountInString(note) > MaxAccessRequestNote:
		return invalid("La nota admite %d caracteres.", MaxAccessRequestNote)
	}
	have, err := s.az.ProjectRole(ctx, c.Actor, res)
	if err != nil {
		return err
	}
	me := c.Actor.ID
	if have.AtLeast(role) {
		// Lo que ya se tiene solo se vuelve a pedir para renovarlo, cuando está por caducar (accesos_renovar.go).
		if renew, _, ok, err := s.RenewableAccess(ctx, p, me); err != nil {
			return err
		} else if !ok || renew != role {
			return conflict("Ya tienes ese rol o uno mayor en este proyecto. La renovación se pide cuando a tu acceso le faltan menos de 30 días.")
		}
	}
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		blocked, err := q.IsBlockedInProject(ctx, store.IsBlockedInProjectParams{ProjectID: p.ID, Roots: []uuid.UUID{me}})
		if err != nil {
			return err
		}
		if _, err := q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: p.OrgID, Roots: []uuid.UUID{me}}); err == nil {
			blocked = true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if blocked {
			return forbidden("No puedes pedir acceso a este proyecto.")
		}
		if err := q.ExpireAccessRequests(ctx, me); err != nil {
			return err
		}
		if _, err := q.GetPendingAccessRequest(ctx, store.GetPendingAccessRequestParams{ProjectID: p.ID, UserID: me}); err == nil {
			return conflict("Ya tienes una petición pendiente para este proyecto.")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := q.CountAccessRequests(ctx, store.CountAccessRequestsParams{OrgID: p.OrgID, UserID: me})
		if err != nil {
			return err
		}
		if n.Pending >= MaxAccessRequestsPending {
			return invalid("Tienes %d peticiones de acceso sin contestar, que es el tope: retira alguna o espera la respuesta.", n.Pending)
		}
		if n.Today >= MaxAccessRequestsPerDay {
			oldest, err := q.OldestAccessRequestSince(ctx, store.OldestAccessRequestSinceParams{OrgID: p.OrgID, UserID: me})
			if err != nil {
				return err
			}
			return dayLimit(oldest.Time, s.now(), "Llegaste al máximo de %d peticiones de acceso en 24 horas (cuentan las retiradas y las contestadas).", MaxAccessRequestsPerDay)
		}
		if _, err := q.CreateAccessRequest(ctx, store.CreateAccessRequestParams{ProjectID: p.ID, UserID: me, Role: string(role), Note: note}); isUnique(err) {
			return conflict("Ya tienes una petición pendiente para este proyecto.")
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAccessRequested, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle, "rol": role}}.By(c.Actor))
	})
	if err == nil && s.OnAccessAsked != nil {
		s.OnAccessAsked(ctx, p, me)
	}
	return err
}

// WithdrawAccessRequest retira la petición pendiente de quien llama.
func (s *Service) WithdrawAccessRequest(ctx context.Context, c Caller, p store.Project) error {
	if !c.Actor.IsHuman() || !s.az.Can(ctx, c.Actor, authz.ProjectComment, authz.ProjectRes(p)) {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectComment, "project", p.Slug)
	}
	return s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		req, err := q.GetPendingAccessRequest(ctx, store.GetPendingAccessRequestParams{ProjectID: p.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("No tienes ninguna petición pendiente en este proyecto.")
		} else if err != nil {
			return err
		}
		if n, err := q.CloseAccessRequest(ctx, store.CloseAccessRequestParams{Status: "anulada", ID: req.ID, ProjectID: p.ID}); err != nil {
			return err
		} else if n == 0 {
			return errAccessRequestGone
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAccessWithdrawn, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle}}.By(c.Actor))
	})
}

// MyAccessRequest es la petición pendiente de quien llama; nil si no tiene.
func (s *Service) MyAccessRequest(ctx context.Context, c Caller, p store.Project) (mine *store.GetPendingAccessRequestRow, err error) {
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		row, err := q.GetPendingAccessRequest(ctx, store.GetPendingAccessRequestParams{ProjectID: p.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		mine = &row
		return err
	})
	return mine, err
}

// AccessRequests son las peticiones pendientes del proyecto, para quien lo mantiene.
func (s *Service) AccessRequests(ctx context.Context, c Caller, p store.Project) (rows []store.ListAccessRequestsRow, err error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return nil, err
	}
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) (err error) {
		rows, err = q.ListAccessRequests(ctx, p.ID)
		return err
	})
	return rows, err
}

// pendingRequest lee una petición pendiente del proyecto y a quien la hizo. Antes pide ser dueño: a quien no lo es no se le
// dice si existe.
func (s *Service) pendingRequest(ctx context.Context, c Caller, p store.Project, id uuid.UUID) (req store.GetAccessRequestRow, u store.User, err error) {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return req, u, err
	}
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) (err error) {
		if req, err = q.GetAccessRequest(ctx, store.GetAccessRequestParams{ID: id, ProjectID: p.ID}); errors.Is(err, pgx.ErrNoRows) {
			return errAccessRequestGone
		} else if err != nil {
			return err
		}
		u, err = q.GetUser(ctx, req.UserID)
		return err
	})
	return req, u, err
}

// ApproveAccessRequest da el rol pedido (o el que diga role), con la fecha en que caduca si se pone. Devuelve a quien lo pidió.
func (s *Service) ApproveAccessRequest(ctx context.Context, c Caller, p store.Project, id uuid.UUID, role authz.Role, until *time.Time) (store.User, error) {
	req, u, err := s.pendingRequest(ctx, c, p, id)
	if err != nil {
		return u, err
	}
	if role == "" {
		role = authz.Role(req.Role)
	}
	if role == authz.RoleOwner {
		return u, invalid("Aceptar una petición no nombra dueños: hazlo en Acceso.")
	}
	// Renovar solo cambia la fecha: el rol propio que acompañe al acceso se queda.
	if string(role) == req.Role {
		held, dated, err := s.datedRole(ctx, p, u.ID)
		if err != nil {
			return u, err
		}
		if dated && held.Role == req.Role {
			if until == nil || !until.After(held.ExpiresAt.Time) {
				return u, invalid("Es una renovación: pon una fecha posterior a la que tiene. Para quitar la fecha, hazlo en Acceso.")
			}
			return u, s.SetProjectRoleExpiry(ctx, c, p, held.ID, until)
		}
	}
	return u, s.SetProjectUserRoleUntil(ctx, c, p, u.Handle, role, until)
}

// RejectAccessRequest rechaza una petición pendiente. No da ni quita nada.
func (s *Service) RejectAccessRequest(ctx context.Context, c Caller, p store.Project, id uuid.UUID) (store.User, error) {
	_, u, err := s.pendingRequest(ctx, c, p, id)
	if err != nil {
		return u, err
	}
	return u, s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		by := c.Actor.ID
		if n, err := q.CloseAccessRequest(ctx, store.CloseAccessRequestParams{Status: "rechazada", DecidedBy: &by, ID: id, ProjectID: p.ID}); err != nil {
			return err
		} else if n == 0 {
			return errAccessRequestGone
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAccessRejected, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle}}.By(c.Actor))
	})
}

// AccessRequestDeciders son los nombres de usuario a los que se avisa de una petición.
func (s *Service) AccessRequestDeciders(ctx context.Context, p store.Project) (handles []string, err error) {
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) (err error) {
		handles, err = q.ListAccessRequestDeciders(ctx, store.ListAccessRequestDecidersParams{OrgID: p.OrgID, ProjectID: p.ID})
		return err
	})
	return handles, err
}
