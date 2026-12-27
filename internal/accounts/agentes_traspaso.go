package accounts

// Pasar la responsabilidad de un agente a otra persona. La pide quien responde hoy por él y la acepta la otra: las dos, con
// su sesión en la web (ningún token ni agente cambia quién responde). Al aceptar se cortan todas las credenciales del agente
// (quien las guardaba ya no responde por él) y pierde lo que tenía en organizaciones donde la nueva responsable no está.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los frenos para que pedirlo no sirva para molestar. Hay además una sola petición sin contestar por agente.
const (
	AgentTransferTTL           = 7 * 24 * time.Hour
	MaxAgentTransfersPerDay    = 10 // que una persona pide en 24 horas
	MaxPendingAgentTransfersTo = 20 // sin contestar por persona
)

// AgentTransferGone es la respuesta a contestar o anular una petición que no está, sea o no de quien pregunta.
var AgentTransferGone = textos.OrgAErrRequestGone.En(idioma.ES)

// personSession dice si c es una persona con su sesión, sin token.
func personSession(c Caller) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return errFijo(KindForbidden, textos.OrgAErrResponsibleWho)
	}
	return nil
}

// ownAgent exige que c sea hoy quien responde por el agente: ni quien administra la instalación lo pide por otra persona.
func (s *Service) ownAgent(ctx context.Context, c Caller, agent store.User) error {
	if err := personSession(c); err != nil {
		return err
	}
	if agent.Kind != "agent" || agent.DeletedAt.Valid || agent.ResponsibleUserID == nil || *agent.ResponsibleUserID != c.Actor.ID {
		return errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	return s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), nil, "agent", agent.Handle)
}

// RequestAgentTransfer pide a la persona `handle` que responda por el agente. Pedir no le da nada.
func (s *Service) RequestAgentTransfer(ctx context.Context, c Caller, agent store.User, handle string) (store.AgentTransfer, store.User, error) {
	var out store.AgentTransfer
	var to store.User
	if err := s.ownAgent(ctx, c, agent); err != nil {
		return out, to, err
	}
	if agent.DisabledAt.Valid {
		return out, to, errCon1(KindConflict, textos.OrgAErrReactivateToMove, agent.Handle)
	}
	to, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (to.Kind != "person" || to.DisabledAt.Valid || to.DeletedAt.Valid || to.QuarantinedAt.Valid) {
		return out, store.User{}, errFijo(KindNotFound, textos.OrgAErrNobodyToAsk)
	}
	if err != nil {
		return out, to, err
	}
	if to.ID == c.Actor.ID {
		return out, to, errCon1(KindInvalid, textos.OrgAErrAlreadyYours, agent.Handle)
	}
	if mine, err := s.q.HasBlockedInviter(ctx, store.HasBlockedInviterParams{Blocker: c.Actor.ID, Inviter: to.ID}); err != nil {
		return out, to, err
	} else if mine {
		return out, to, errFijo(KindConflict, textos.OrgAErrBlockedAccount)
	}
	ctx = cutEverywhere(ctx)
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		if err := q.LockAgentsOfPerson(ctx, c.Actor.ID); err != nil { // los topes no se saltan pidiendo dos a la vez
			return err
		}
		if err := q.ExpireAgentTransfers(ctx, agent.ID); err != nil {
			return err
		}
		if n, err := q.CountAgentTransfersSent(ctx, store.CountAgentTransfersSentParams{FromUser: c.Actor.ID, Since: ts(s.now().Add(-24 * time.Hour))}); err != nil {
			return err
		} else if n >= MaxAgentTransfersPerDay {
			return errCon1(KindConflict, textos.OrgAErrTransfersPerDay, MaxAgentTransfersPerDay)
		}
		if n, err := q.CountAgentTransfersTo(ctx, to.ID); err != nil {
			return err
		} else if n >= MaxPendingAgentTransfersTo {
			return errFijo(KindConflict, textos.OrgAErrTooManyTransfers)
		}
		var err error
		if out, err = q.CreateAgentTransfer(ctx, store.CreateAgentTransferParams{AgentID: agent.ID, FromUser: c.Actor.ID, ToUser: to.ID,
			ExpiresAt: ts(s.now().Add(AgentTransferTTL))}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentTransferRequested, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
			Detail: map[string]any{"a": to.Handle}}.By(c.Actor))
	})
	if isUnique(err) {
		return out, to, errCon1(KindConflict, textos.OrgAErrTransferPending, agent.Handle)
	}
	return out, to, err
}

// CancelAgentTransfer anula la petición pendiente sobre un agente propio.
func (s *Service) CancelAgentTransfer(ctx context.Context, c Caller, agent store.User) error {
	if err := s.ownAgent(ctx, c, agent); err != nil {
		return err
	}
	return s.tx(ctx, nil, func(q *store.Queries) error {
		p, err := q.GetPendingAgentTransfer(ctx, agent.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		if err != nil {
			return err
		}
		if n, err := q.CloseAgentTransfer(ctx, store.CloseAgentTransferParams{ID: p.ID, Outcome: "cancelled"}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentTransferCancelled, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
			Detail: map[string]any{"a": p.ToHandle}}.By(c.Actor))
	})
}

// incomingAgent lee la petición id dirigida a c; a quien no, se le responde como si no existiera.
func incomingAgent(ctx context.Context, q *store.Queries, c Caller, id uuid.UUID) (store.AgentTransfer, store.User, error) {
	var agent store.User
	gone := errFijo(KindNotFound, textos.OrgAErrRequestGone)
	t, err := q.GetAgentTransferTo(ctx, store.GetAgentTransferToParams{ID: id, ToUser: c.Actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, agent, gone
	}
	if err != nil {
		return t, agent, err
	}
	if blocked, err := q.BlocksBetween(ctx, store.BlocksBetweenParams{RootA: []uuid.UUID{c.Actor.ID}, RootB: []uuid.UUID{t.FromUser}}); err != nil {
		return t, agent, err
	} else if blocked {
		return t, agent, gone
	}
	agent, err = q.GetUser(ctx, t.AgentID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (agent.DeletedAt.Valid || agent.DisabledAt.Valid ||
		agent.ResponsibleUserID == nil || *agent.ResponsibleUserID != t.FromUser) {
		return t, agent, gone
	}
	return t, agent, err
}

// AcceptAgentTransfer acepta: c pasa a responder por el agente. Devuelve el agente y quién respondía antes. La web pide
// además confirmar quién es.
func (s *Service) AcceptAgentTransfer(ctx context.Context, c Caller, id uuid.UUID) (agent, previous store.User, err error) {
	if err := personSession(c); err != nil {
		return agent, previous, err
	}
	// Recibir un agente es como crearlo: no vale una sesión recortada a una organización.
	if err := s.must(ctx, c, authz.AgentCreate, authz.UserRes(c.Actor.ID), nil, "user", c.Actor.Handle); err != nil {
		return agent, previous, err
	}
	ctx = cutEverywhere(ctx)
	_, agent, err = incomingAgent(ctx, s.q, c, id)
	if err != nil {
		return store.User{}, previous, err
	}
	const reason = "el agente cambió de responsable" // idioma: no, motivo que se guarda
	var cut CutDone
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		if err := lockOut(ctx, q, agent.ID); err != nil {
			return err
		}
		if _, err := q.LockAgentForTransfer(ctx, agent.ID); err != nil {
			return err
		}
		t, cur, err := incomingAgent(ctx, q, c, id)
		if err != nil {
			return err
		}
		if ok, err := Active(ctx, q, c.Actor.ID); err != nil {
			return err
		} else if !ok {
			return errStale
		}
		if ok, err := Active(ctx, q, t.FromUser); err != nil {
			return err
		} else if !ok {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		if err := s.agentRoom(ctx, q, c, c.Actor.ID, cur.ID); err != nil {
			return err
		}
		if n, err := q.CloseAgentTransfer(ctx, store.CloseAgentTransferParams{ID: id, Outcome: "accepted"}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		by := c.Actor.ID
		if cut, err = RevokeAccess(ctx, q, Cut{User: cur.ID, By: &by, Reason: reason}); err != nil {
			return err
		}
		if err := q.WithdrawQuestionsOnAgentTransfer(ctx, cur.ID); err != nil {
			return err
		}
		if err := q.DropErrandsOnAgentTransfer(ctx, cur.ID); err != nil {
			return err
		}
		if err := q.DropAgentTeamsOutside(ctx, store.DropAgentTeamsOutsideParams{Agent: cur.ID, Person: by}); err != nil {
			return err
		}
		n, err := q.DropAgentProjectRolesOutside(ctx, store.DropAgentProjectRolesOutsideParams{Agent: cur.ID, Person: by})
		if err != nil {
			return err
		}
		cut.ProjectRoles += n
		if err := q.DropAgentOrgsOutside(ctx, store.DropAgentOrgsOutsideParams{Agent: cur.ID, Person: by}); err != nil {
			return err
		}
		if n, err := q.SetAgentResponsibleUser(ctx, store.SetAgentResponsibleUserParams{ID: cur.ID, Person: by, Previous: t.FromUser}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		if previous, err = q.GetUser(ctx, t.FromUser); err != nil {
			return err
		}
		cur.ResponsibleUserID, cur.AgentPublic = &by, false
		agent = cur
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentTransferred, ResourceKind: "agent", ResourceID: cur.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"de": previous.Handle, "a": c.Actor.Handle})}.By(c.Actor))
	})
	if errors.Is(err, errStale) {
		return store.User{}, store.User{}, s.denied(ctx, c, nil, authz.AgentCreate, "user", c.Actor.Handle)
	}
	if err != nil {
		return store.User{}, store.User{}, err
	}
	s.NotifyRevokedRunners(ctx, cut.Runners, reason)
	return agent, previous, nil
}

// RejectAgentTransfer dice que no.
func (s *Service) RejectAgentTransfer(ctx context.Context, c Caller, id uuid.UUID) error {
	if err := personSession(c); err != nil {
		return err
	}
	ctx = cutEverywhere(ctx)
	return s.tx(ctx, nil, func(q *store.Queries) error {
		_, agent, err := incomingAgent(ctx, q, c, id)
		if err != nil {
			return err
		}
		if n, err := q.CloseAgentTransfer(ctx, store.CloseAgentTransferParams{ID: id, Outcome: "rejected"}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrRequestGone)
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentTransferRejected, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP}.By(c.Actor))
	})
}
