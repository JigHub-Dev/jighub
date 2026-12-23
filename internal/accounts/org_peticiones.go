package accounts

// Pedir entrar en una organización que ya se ve (internal/web/ayuda/permisos.md). Lo pide una persona para sí; lo contesta un
// dueño en la web, y aceptar es sumarla por el camino de siempre (AddMember). Una organización que no se ve contesta igual que
// una que no existe, en todo lo de este archivo.

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	// MaxOrgAccessRequestsPending son las peticiones sin contestar de una persona, sumando organizaciones.
	MaxOrgAccessRequestsPending = 5
	// MaxOrgAccessRequestsPerDay son las que puede hacer en un día, contando las retiradas y las contestadas.
	MaxOrgAccessRequestsPerDay = 10
	// MaxOrgAccessRequestsWaiting son las que una organización puede tener esperando.
	MaxOrgAccessRequestsWaiting = 100
)

const noSuchOrg = "No existe esa organización o no tienes acceso."

// OrgForAccessRequest es la organización de ese nombre si quien llama la ve (o ya tiene una petición en ella).
func (s *Service) OrgForAccessRequest(ctx context.Context, c Caller, slug string) (store.Organization, error) {
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Organization{}, notFound(noSuchOrg)
	}
	if err != nil {
		return store.Organization{}, err
	}
	seen, err := s.seesOrg(ctx, c, org)
	if err != nil {
		return store.Organization{}, err
	}
	if !seen {
		return store.Organization{}, notFound(noSuchOrg)
	}
	return org, nil
}

// seesOrg es la regla de community.OrgShown (ese paquete importa este), más estrecha con las credenciales: un token acotado
// fuera de la organización no la ve.
func (s *Service) seesOrg(ctx context.Context, c Caller, org store.Organization) (bool, error) {
	if c.Actor.IsAnonymous() || c.Actor.Token.Limited(org.ID) {
		return false, nil
	}
	if !org.Private {
		return true, nil
	}
	role, err := s.az.OrgRole(ctx, c.Actor, org.ID)
	if err != nil || role != authz.RoleNone {
		return err == nil, err
	}
	visible, err := s.az.VisibleProjects(ctx, c.Actor)
	if err != nil {
		return false, err
	}
	for _, p := range visible {
		if p.OrgID == org.ID {
			return true, nil
		}
	}
	mine, err := s.MyOrgAccessRequest(ctx, c, org)
	return mine != nil, err
}

func (s *Service) mayAskOrg(ctx context.Context, c Caller) bool {
	return c.Actor.IsHuman() && s.az.Can(ctx, c.Actor, authz.UserCommunity, authz.UserRes(c.Actor.ID))
}

// RequestOrgAccess pide, para quien llama, entrar en una organización que ve. El rol lo elige quien acepta.
func (s *Service) RequestOrgAccess(ctx context.Context, c Caller, slug, note string) error {
	org, err := s.OrgForAccessRequest(ctx, c, slug)
	if err != nil {
		return err
	}
	// Ganar acceso es de una persona: un agente no lo pide.
	if !s.mayAskOrg(ctx, c) {
		return s.denied(ctx, c, &org.ID, authz.UserCommunity, "org", org.Slug)
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxAccessRequestNote {
		return invalid("La nota admite %d caracteres.", MaxAccessRequestNote)
	}
	if _, err := s.q.GetPersonalSpaceOwner(rls.Maintenance(ctx, "pedir entrar: saber si es un espacio personal"), org.ID); err == nil {
		return invalid("Un espacio personal no admite miembros: pide acceso a un proyecto.")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	me := c.Actor.ID
	all := rls.Maintenance(ctx, "pedir entrar en una organización: los topes cuentan las peticiones de la persona en todas")
	err = s.txIn(all, &org.ID, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockInviter(ctx, me); err != nil { // dos a la vez no pasan el tope
			return err
		}
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: me}); err == nil {
			return conflict("Ya eres de %s.", org.Name)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		u, err := q.GetUser(ctx, me)
		if err != nil {
			return err
		}
		refused := forbidden("No puedes pedir entrar en esta organización.")
		if _, err := q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: org.ID, Roots: []uuid.UUID{me}}); err == nil {
			return refused
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if off, err := scimOff(ctx, q, org.ID, u); err != nil {
			return err
		} else if off {
			return refused
		}
		if err := q.ExpireOrgAccessRequests(ctx, me); err != nil {
			return err
		}
		if _, err := q.GetPendingOrgAccessRequest(ctx, store.GetPendingOrgAccessRequestParams{OrgID: org.ID, UserID: me}); err == nil {
			return conflict("Ya tienes una petición pendiente para esta organización.")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := q.CountOrgAccessRequests(ctx, me)
		if err != nil {
			return err
		}
		if n.Pending >= MaxOrgAccessRequestsPending {
			return invalid("Tienes %d peticiones para entrar sin contestar, que es el tope: retira alguna o espera la respuesta.", n.Pending)
		}
		if n.Today >= MaxOrgAccessRequestsPerDay {
			oldest, err := q.OldestOrgAccessRequestSince(ctx, me)
			if err != nil {
				return err
			}
			return dayLimit(oldest.Time, s.now(), "Llegaste al máximo de %d peticiones para entrar en 24 horas (cuentan las retiradas y las contestadas).", MaxOrgAccessRequestsPerDay)
		}
		if waiting, err := q.CountOrgAccessRequestsWaiting(ctx, org.ID); err != nil {
			return err
		} else if waiting >= MaxOrgAccessRequestsWaiting {
			return conflict("La organización ya tiene demasiadas peticiones esperando. Vuelve a intentarlo más adelante.")
		}
		if _, err := q.CreateOrgAccessRequest(ctx, store.CreateOrgAccessRequestParams{OrgID: org.ID, UserID: me, Note: note}); isUnique(err) {
			return conflict("Ya tienes una petición pendiente para esta organización.")
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAccessRequested, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle}}.By(c.Actor))
	})
	if err == nil && s.OnOrgAccessAsked != nil {
		s.OnOrgAccessAsked(ctx, org, me)
	}
	return err
}

// WithdrawOrgAccessRequest retira la petición pendiente de quien llama.
func (s *Service) WithdrawOrgAccessRequest(ctx context.Context, c Caller, slug string) error {
	org, err := s.OrgForAccessRequest(ctx, c, slug)
	if err != nil {
		return err
	}
	if !s.mayAskOrg(ctx, c) {
		return s.denied(ctx, c, &org.ID, authz.UserCommunity, "org", org.Slug)
	}
	return s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		req, err := q.GetPendingOrgAccessRequest(ctx, store.GetPendingOrgAccessRequestParams{OrgID: org.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("No tienes ninguna petición pendiente en esta organización.")
		} else if err != nil {
			return err
		}
		if n, err := q.CloseOrgAccessRequest(ctx, store.CloseOrgAccessRequestParams{Status: "anulada", ID: req.ID, OrgID: org.ID}); err != nil {
			return err
		} else if n == 0 {
			return errAccessRequestGone
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAccessWithdrawn, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle}}.By(c.Actor))
	})
}

// MyOrgAccessRequest es la petición pendiente de quien llama; nil si no tiene.
func (s *Service) MyOrgAccessRequest(ctx context.Context, c Caller, org store.Organization) (mine *store.GetPendingOrgAccessRequestRow, err error) {
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		row, err := q.GetPendingOrgAccessRequest(ctx, store.GetPendingOrgAccessRequestParams{OrgID: org.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		mine = &row
		return err
	})
	return mine, err
}

// OrgAccessRequests son las peticiones pendientes, para quien gestiona las invitaciones de la organización.
func (s *Service) OrgAccessRequests(ctx context.Context, c Caller, org store.Organization) (rows []store.ListOrgAccessRequestsRow, err error) {
	act, res, kind, name := linkPerm(c, org, nil) // con un token, org.invites marcado
	if err := s.must(ctx, c, act, res, &org.ID, kind, name); err != nil {
		return nil, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		rows, err = q.ListOrgAccessRequests(ctx, org.ID)
		return err
	})
	return rows, err
}

// decidableOrgRequest lee una petición y a quien la hizo. Antes pide ser una persona que gestiona miembros: a los demás no se
// les dice si existe.
func (s *Service) decidableOrgRequest(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) (u store.User, err error) {
	if c.Actor.Token != nil {
		return u, s.denied(ctx, c, &org.ID, authz.OrgMembersManage, "org", org.Slug)
	}
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return u, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		req, err := q.GetOrgAccessRequest(ctx, store.GetOrgAccessRequestParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errAccessRequestGone
		} else if err != nil {
			return err
		}
		if u, err = q.GetUser(ctx, req.UserID); err != nil {
			return err
		}
		if off, err := scimOff(ctx, q, org.ID, u); err != nil {
			return err
		} else if off {
			return forbidden("El proveedor de identidad de la organización dio de baja esta cuenta: hay que reactivarla allí.")
		}
		return nil
	})
	return u, err
}

// ApproveOrgAccessRequest suma a quien lo pidió con ese rol (vacío: lector). Aceptar no nombra dueños.
func (s *Service) ApproveOrgAccessRequest(ctx context.Context, c Caller, org store.Organization, id uuid.UUID, role authz.Role) (store.User, error) {
	u, err := s.decidableOrgRequest(ctx, c, org, id)
	if err != nil {
		return u, err
	}
	if role == "" {
		role = authz.RoleReader
	}
	if role == authz.RoleOwner {
		return u, invalid("Aceptar una petición no nombra dueños: hazlo en Miembros.")
	}
	return u, s.AddMember(ctx, c, org, u.Handle, role)
}

// RejectOrgAccessRequest rechaza una petición pendiente. No da ni quita nada.
func (s *Service) RejectOrgAccessRequest(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) (store.User, error) {
	u, err := s.decidableOrgRequest(ctx, c, org, id)
	if err != nil {
		return u, err
	}
	return u, s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		by := c.Actor.ID
		if n, err := q.CloseOrgAccessRequest(ctx, store.CloseOrgAccessRequestParams{Status: "rechazada", DecidedBy: &by, ID: id, OrgID: org.ID}); err != nil {
			return err
		} else if n == 0 {
			return errAccessRequestGone
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAccessRejected, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle}}.By(c.Actor))
	})
}

// OrgAccessRequestDeciders son los dueños a los que se avisa de una petición.
func (s *Service) OrgAccessRequestDeciders(ctx context.Context, org store.Organization) (handles []string, err error) {
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		handles, err = q.ListOrgAccessRequestDeciders(ctx, org.ID)
		return err
	})
	return handles, err
}

// askedToJoin dice si esa cuenta está pidiendo entrar: ya dijo que sí, así que sumarla no le manda una invitación.
func askedToJoin(ctx context.Context, q *store.Queries, org, user uuid.UUID) (bool, error) {
	_, err := q.GetPendingOrgAccessRequest(ctx, store.GetPendingOrgAccessRequestParams{OrgID: org, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
