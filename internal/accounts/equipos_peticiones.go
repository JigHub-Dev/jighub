package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Pedir unirse a un equipo y mantenedores de equipo (docs/diseno/pedir-unirse-a-un-equipo.md). Contesta quien administra los
// equipos de la organización o es mantenedor de ese; para aceptar, como para sumar, hay que tener ya lo que el equipo da.

const (
	// MaxTeamRequestsPending son las peticiones sin contestar de una persona en una organización.
	MaxTeamRequestsPending = 5
	// MaxTeamRequestsPerDay son las que puede hacer en un día, contando las anuladas y las contestadas.
	MaxTeamRequestsPerDay = 10
	// maxTeamDeciders son las personas a las que se avisa de una petición.
	maxTeamDeciders = 5
)

var (
	errTeamFedNoRequest = invalid("Ese equipo lo llena el proveedor de identidad y no se pide desde aquí: pídeselo a quien administra el directorio de tu organización.")
	errTeamFedNoChange  = forbidden("Ese equipo lo llena el proveedor de identidad: sus miembros se cambian en el directorio.")
	errRequestGone      = conflict("Esa petición ya no está pendiente.")
)

// ProviderFills dice si el proveedor de identidad llena este equipo (no un subequipo suyo): está conectado y la organización
// tiene algún token SCIM vivo.
func (s *Service) ProviderFills(ctx context.Context, org, team uuid.UUID) (bool, error) {
	return providerFills(ctx, s.q, org, team)
}

func providerFills(ctx context.Context, q *store.Queries, org, team uuid.UUID) (bool, error) {
	fed, err := q.ListProviderFedTeams(ctx, team)
	if err != nil {
		return false, err
	}
	for _, t := range fed {
		if t.ID == team {
			n, err := q.CountActiveScimTokens(ctx, org)
			return n > 0, err
		}
	}
	return false, nil
}

// TeamWithinReach dice si quien llama tiene ya todo lo que el equipo da, que es lo que hace falta para sumar a alguien.
func (s *Service) TeamWithinReach(ctx context.Context, c Caller, team uuid.UUID) (bool, error) {
	err := teamWithinReach(ctx, s.q, c.Actor, team)
	if errors.Is(err, errTeamAbove) {
		return false, nil
	}
	return err == nil, err
}

// teamMembersPermit es el permiso para cambiar quién está en un equipo. byMaintainer: se tiene solo por ser mantenedor de ese
// equipo, y dentro de la transacción hay que volver a mirarlo (stillMaintains).
func (s *Service) teamMembersPermit(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) (p permit, byMaintainer bool, err error) {
	res := authz.OrgRes(org.ID)
	act := teamPerm(c)
	if s.az.Can(ctx, c.Actor, act, res) {
		return s.allowed(c, act, res, org.ID, "org", org.Slug), false, nil
	}
	maintains, err := s.q.IsTeamMaintainer(ctx, store.IsTeamMaintainerParams{TeamID: teamID, OrgID: org.ID, UserID: c.Actor.ID})
	if err != nil {
		return permit{}, false, err
	}
	if !maintains || !s.az.Can(ctx, c.Actor, authz.OrgTeamParticipate, res) {
		return permit{}, false, s.denied(ctx, c, &org.ID, act, "org", org.Slug)
	}
	return s.allowed(c, authz.OrgTeamParticipate, res, org.ID, "org", org.Slug), true, nil
}

// stillMaintains, con el cerrojo de la organización tomado. errStale hace que locked lo niegue y lo audite.
func stillMaintains(ctx context.Context, q *store.Queries, c Caller, org, team uuid.UUID) error {
	ok, err := q.IsTeamMaintainer(ctx, store.IsTeamMaintainerParams{TeamID: team, OrgID: org, UserID: c.Actor.ID})
	if err == nil && !ok {
		return errStale
	}
	return err
}

// addToTeam suma a u a t con las comprobaciones de siempre, cierra su petición pendiente y lo audita. byMaintainer: lo hace un
// mantenedor del equipo, que solo suma personas y no toca lo que llena el proveedor.
func addToTeam(ctx context.Context, q *store.Queries, c Caller, org store.Organization, t store.Team, u store.User, byMaintainer bool) error {
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err != nil {
		return atField(invalid("@%s no es de la organización: súmalo primero como miembro.", u.Handle), badTeamMember)
	}
	if err := stillEnabled(ctx, q, u.ID); err != nil {
		return err
	}
	if byMaintainer {
		if fed, err := providerFills(ctx, q, org.ID, t.ID); err != nil {
			return err
		} else if fed {
			return errTeamFedNoChange
		}
		// Sumar a un agente es dar el acceso a quien tenga sus tokens: eso lo decide quien administra equipos.
		if u.Kind != "person" {
			return forbidden("Un mantenedor del equipo solo suma personas: a un agente lo suma quien administra los equipos de la organización.")
		}
	}
	if err := teamWithinReach(ctx, q, c.Actor, t.ID); err != nil {
		return err
	}
	already, err := q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: t.ID, UserID: u.ID})
	if err != nil {
		return err
	}
	if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: t.ID, OrgID: org.ID, UserID: u.ID}); err != nil {
		return err
	}
	by := c.Actor.ID
	asked, err := q.AcceptPendingTeamJoinRequest(ctx, store.AcceptPendingTeamJoinRequestParams{DecidedBy: &by, TeamID: t.ID, UserID: u.ID})
	if err != nil {
		return err
	}
	detail := map[string]any{"usuario": u.Handle}
	if asked > 0 {
		detail["por_peticion"] = true
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamMemberAdded, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
		Detail: detail}.By(c.Actor)); err != nil || already {
		return err
	}
	// La línea de quien entra, para su registro de seguridad. Sin organización, para no repetir la de arriba en la suya.
	joined := map[string]any{"organización": org.Slug, "equipo": t.Slug, "aprobado_por": c.Actor.Handle}
	if asked > 0 { // la respuesta a su petición ya le avisa
		joined["por_peticion"] = true
	}
	return audit.Write(ctx, q, audit.Event{Action: audit.TeamJoined, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP, Detail: joined}.By(c.Actor))
}

func teamOf(ctx context.Context, q *store.Queries, org, team uuid.UUID) (store.Team, error) {
	t, err := q.GetTeam(ctx, team)
	if err != nil || t.OrgID != org {
		return store.Team{}, notFound("Ese equipo no existe.")
	}
	return t, nil
}

// RequestTeamJoin pide, para quien llama, entrar a un equipo de una organización de la que ya es miembro.
func (s *Service) RequestTeamJoin(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgTeamParticipate, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamParticipate, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		// La administración de la instalación pasa el permiso sin ser miembro: aquí hay que serlo.
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID}); errors.Is(err, pgx.ErrNoRows) {
			return forbidden("Solo los miembros de la organización piden entrar a sus equipos.")
		} else if err != nil {
			return err
		}
		if in, err := q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: teamID, UserID: c.Actor.ID}); err != nil {
			return err
		} else if in {
			return conflict("Ya estás en ese equipo.")
		}
		if fed, err := providerFills(ctx, q, org.ID, teamID); err != nil {
			return err
		} else if fed {
			return errTeamFedNoRequest
		}
		if _, err := q.GetPendingTeamJoinRequest(ctx, store.GetPendingTeamJoinRequestParams{TeamID: teamID, UserID: c.Actor.ID}); err == nil {
			return conflict("Ya tienes una petición pendiente para ese equipo.")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := q.CountTeamJoinRequests(ctx, store.CountTeamJoinRequestsParams{OrgID: org.ID, UserID: c.Actor.ID})
		if err != nil {
			return err
		}
		if n.Pending >= MaxTeamRequestsPending {
			return invalid("Tienes %d peticiones de equipo sin contestar, que es el tope: anula alguna o espera la respuesta.", n.Pending)
		}
		if n.Today >= MaxTeamRequestsPerDay {
			oldest, err := q.OldestTeamJoinRequestSince(ctx, store.OldestTeamJoinRequestSinceParams{OrgID: org.ID, UserID: c.Actor.ID})
			if err != nil {
				return err
			}
			return dayLimit(oldest.Time, s.now(), "Llegaste al máximo de %d peticiones para entrar a equipos en 24 horas (cuentan las anuladas y las contestadas).", MaxTeamRequestsPerDay)
		}
		if _, err := q.CreateTeamJoinRequest(ctx, store.CreateTeamJoinRequestParams{OrgID: org.ID, TeamID: teamID, UserID: c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamJoinRequested, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle}}.By(c.Actor))
	})
	return err
}

// CancelTeamJoin anula la petición pendiente de quien llama.
func (s *Service) CancelTeamJoin(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgTeamParticipate, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamParticipate, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		req, err := q.GetPendingTeamJoinRequest(ctx, store.GetPendingTeamJoinRequestParams{TeamID: teamID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errRequestGone
		} else if err != nil {
			return err
		}
		if _, err := q.CloseTeamJoinRequest(ctx, store.CloseTeamJoinRequestParams{Status: "anulada", ID: req.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamJoinCancelled, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": c.Actor.Handle}}.By(c.Actor))
	})
}

// TeamAnswer es una petición de equipo recién contestada, con quién la contestó y quién la hizo.
type TeamAnswer struct {
	By      authz.Actor
	To      store.User
	Org     store.Organization
	Team    store.Team
	Request uuid.UUID
	Accept  bool
	// AskedForThem: la pidió otra cuenta para To, no To.
	AskedForThem bool
}

// DecideTeamJoin acepta o rechaza una petición pendiente. Aceptar es sumar al equipo. Rechazar no da nada: quien administra
// los equipos puede siempre, aunque no llegue a los proyectos del equipo. Devuelve a quien la hizo, para avisarle.
func (s *Service) DecideTeamJoin(ctx context.Context, c Caller, org store.Organization, teamID, requestID uuid.UUID, accept bool) (store.User, error) {
	if accept && !c.Actor.IsHuman() { // aceptar es dar acceso
		return store.User{}, errAgentNoAccept
	}
	can, byMaintainer, err := s.teamMembersPermit(ctx, c, org, teamID)
	if err != nil {
		return store.User{}, err
	}
	req, err := s.q.GetTeamJoinRequest(ctx, store.GetTeamJoinRequestParams{ID: requestID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (req.OrgID != org.ID || req.Status != "pendiente") {
		return store.User{}, errRequestGone
	} else if err != nil {
		return store.User{}, err
	}
	u, err := s.q.GetUser(ctx, req.UserID)
	if err != nil {
		return store.User{}, err
	}
	// Un agente solo retira lo que pidió él.
	if !c.Actor.IsHuman() && !askedBy(req, c.Actor.ID) {
		return u, errAgentNotMine
	}
	var team store.Team
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		if byMaintainer {
			if err := stillMaintains(ctx, q, c, org.ID, teamID); err != nil {
				return err
			}
		}
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		team = t
		// Con el cerrojo: pudo anularla o contestarla otro mientras tanto.
		now, err := q.GetTeamJoinRequest(ctx, store.GetTeamJoinRequestParams{ID: requestID, TeamID: teamID})
		if err != nil || now.Status != "pendiente" {
			return errRequestGone
		}
		if accept {
			return addToTeam(ctx, q, c, org, t, u, byMaintainer)
		}
		by := c.Actor.ID
		if n, err := q.CloseTeamJoinRequest(ctx, store.CloseTeamJoinRequestParams{Status: "rechazada", DecidedBy: &by, ID: requestID}); err != nil {
			return err
		} else if n == 0 {
			return errRequestGone
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamJoinRejected, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle}}.By(c.Actor))
	})
	if errors.Is(err, errTeamAbove) {
		_ = s.denied(ctx, c, &org.ID, authz.ProjectAccess, "org", org.Slug) // solo el rastro: el motivo es el de errTeamAbove
	}
	if err == nil && s.OnTeamAnswered != nil {
		s.OnTeamAnswered(ctx, TeamAnswer{By: c.Actor, To: u, Org: org, Team: team, Request: requestID, Accept: accept, AskedForThem: req.RequestedBy != nil})
	}
	return u, err
}

// TeamJoinRequests son las peticiones que esperan en un equipo, para quien puede contestarlas.
func (s *Service) TeamJoinRequests(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) ([]store.ListPendingTeamJoinRequestsRow, error) {
	if _, _, err := s.teamMembersPermit(ctx, c, org, teamID); err != nil {
		return nil, err
	}
	if _, err := teamOf(ctx, s.q, org.ID, teamID); err != nil {
		return nil, err
	}
	return s.q.ListPendingTeamJoinRequests(ctx, teamID)
}

// SetTeamMaintainer nombra o quita como mantenedor del equipo a uno de sus miembros. Lo hace quien administra equipos, y para
// nombrar tiene que tener ya lo que el equipo da: nombrar es delegar el sumar.
func (s *Service) SetTeamMaintainer(ctx context.Context, c Caller, org store.Organization, teamID, userID uuid.UUID, on bool) error {
	if err := s.must(ctx, c, authz.OrgTeamsManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	u, err := s.q.GetUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound("Esa persona no está en el equipo.")
	} else if err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamsManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		if in, err := q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		} else if !in {
			return notFound("Esa persona no está en el equipo.")
		}
		action := audit.TeamMaintainerRemoved
		if on {
			action = audit.TeamMaintainerAdded
			if u.Kind != "person" {
				return invalid("Solo una persona puede ser mantenedora de un equipo.")
			}
			if fed, err := providerFills(ctx, q, org.ID, teamID); err != nil {
				return err
			} else if fed {
				return errTeamFedNoChange
			}
			if err := teamWithinReach(ctx, q, c.Actor, teamID); err != nil {
				return err
			}
		}
		if n, err := q.SetTeamMaintainer(ctx, store.SetTeamMaintainerParams{Maintainer: on, TeamID: teamID, UserID: userID}); err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle}}.By(c.Actor))
	})
	if errors.Is(err, errTeamAbove) {
		_ = s.denied(ctx, c, &org.ID, authz.ProjectAccess, "org", org.Slug)
	}
	return err
}

// TeamDeciders son los nombres de usuario a los que se avisa de una petición: los mantenedores del equipo que tienen lo que da
// y, si no hay ninguno, los dueños y mantenedores de la organización que lo tienen.
func (s *Service) TeamDeciders(ctx context.Context, org store.Organization, teamID uuid.UUID) ([]string, error) {
	// Se pregunta por otras personas: sin la sesión ni la red de quien hace la petición.
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	members, err := s.q.ListOrgMembers(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	ids, err := s.q.ListTeamMaintainers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	maintains := map[uuid.UUID]bool{}
	for _, id := range ids {
		maintains[id] = true
	}
	var out []string
	for _, teamOnly := range []bool{true, false} {
		for _, m := range members {
			manages := m.Role == string(authz.RoleOwner) || m.Role == string(authz.RoleMaintainer)
			if m.Kind != "person" || m.DisabledAt.Valid || teamOnly && !maintains[m.UserID] || !teamOnly && !manages {
				continue
			}
			u, err := s.q.GetUser(ctx, m.UserID)
			if err != nil {
				return nil, err
			}
			if err := teamWithinReach(ctx, s.q, authz.ActorOf(u), teamID); errors.Is(err, errTeamAbove) {
				continue
			} else if err != nil {
				return nil, err
			}
			if out = append(out, m.Handle); len(out) == maxTeamDeciders {
				return out, nil
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out, nil
}
