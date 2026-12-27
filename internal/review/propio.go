package review

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores de la norma «el visto bueno lo da otra persona».
var (
	ErrOwnChange     = idioma.NuevoError(textos.ProyectoBaseBCambioPropio)
	ErrPartyReviewer = idioma.NuevoError(textos.ProyectoBaseBRevisorConParte)
)

// OwnChange dice si el @N es de actor, con la norma de las aprobaciones (approvals.OwnLanded). Si actor es un agente, también lo es
// lo de quien responde por él y lo de quien le dio una credencial que sigue viva. Add la aplica por todos los caminos (web, API y
// MCP); la web la pregunta además para no ofrecer el botón. De un nombre sin cuenta cuentan él, su sesión y la cuenta vinculada.
func (s *Service) OwnChange(ctx context.Context, p conv.Project, tx uint64, actor conv.Actor) (bool, error) {
	landed, err := landedOf(ctx, s.q, p, tx)
	if err != nil {
		return false, err
	}
	who, err := actorsOf(ctx, s.q, p, actor, time.Now())
	if err != nil {
		return false, err
	}
	return anyOwn(ctx, s.q, p, landed, who)
}

// Parties dice quiénes de people (lo que da Candidates) no pueden dar el visto bueno a @tx (clave: el nombre en minúsculas): no se
// les pide revisión. Usa lo que la lista ya trae y pregunta de una vez quién lanzó a los agentes y a qué cuenta está vinculado
// cada carril: las lecturas no crecen con las personas de la organización ni con los nombres que han trabajado en el proyecto.
func (s *Service) Parties(ctx context.Context, p conv.Project, tx uint64, people []Person) (map[string]bool, error) {
	q, ok := s.q.(*memoQ)
	if !ok {
		q = newMemoQ(s.q)
	}
	landed, err := landedOf(ctx, q, p, tx)
	if err != nil {
		return nil, err
	}
	var agents []uuid.UUID
	for _, c := range people {
		if c.Kind == "agent" && c.UserID != nil {
			agents = append(agents, *c.UserID)
		}
	}
	launchers := map[uuid.UUID][]authz.Actor{}
	if len(agents) > 0 {
		rows, err := s.q.ListLiveBackersOfAgents(ctx, agents)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			launchers[r.AgentID] = append(launchers[r.AgentID], authz.Actor{ID: r.ID, Handle: r.Handle})
		}
	}
	names := []string{landed.Agent, landed.Human}
	for _, c := range people {
		if c.UserID == nil {
			names = append(names, c.Name)
		}
	}
	if err := q.recordarVinculos(ctx, p.OrgID, names); err != nil {
		return nil, err
	}
	if err := q.recordarCuentas(ctx, names); err != nil {
		return nil, err
	}
	now := time.Now() // el mismo para todos: con uno por carril, las credenciales del agente vinculado se volverían a pedir
	out := map[string]bool{}
	for _, c := range people {
		var who []authz.Actor
		if c.UserID == nil { // un carril sin cuenta: puede tener un vínculo
			if who, err = actorsOf(ctx, q, p, c.actor(), now); err != nil {
				return nil, err
			}
		} else {
			who = append(who, authz.Actor{ID: *c.UserID, Handle: c.Name})
			if c.ResponsibleID != nil {
				who = append(who, authz.Actor{ID: *c.ResponsibleID, Handle: c.Responsible})
			}
			who = append(who, launchers[*c.UserID]...)
		}
		own, err := anyOwn(ctx, q, p, landed, who)
		if err != nil {
			return nil, err
		}
		if own {
			out[strings.ToLower(c.Name)] = true
		}
	}
	return out, nil
}

func (p Person) actor() conv.Actor { return conv.Actor{Kind: p.Kind, UserID: p.UserID, Name: p.Name} }

// landedOf es lo que hace falta del @N para saber de quién es.
func landedOf(ctx context.Context, q store.Querier, p conv.Project, tx uint64) (approvals.Landed, error) {
	rec, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return approvals.Landed{}, ErrNoLand
	} else if err != nil {
		return approvals.Landed{}, err
	}
	human := ""
	if rec.Human != nil {
		human = *rec.Human
	}
	return approvals.Landed{Tx: tx, Agent: rec.Agent, Human: human, Motive: rec.Motive, LandedMs: rec.LandedAt.Time.UnixMilli()}, nil
}

// anyOwn dice si el cambio es de alguien de who. Ante la duda (un error), no se da el visto bueno.
func anyOwn(ctx context.Context, q store.Querier, p conv.Project, landed approvals.Landed, who []authz.Actor) (bool, error) {
	rule := &approvals.Service{Q: q}
	for _, w := range who {
		own, err := rule.OwnLanded(ctx, store.Project{ID: p.ID, OrgID: p.OrgID}, w, landed)
		if err != nil || own {
			return own, err
		}
	}
	return false, nil
}

// actorsOf son las personas y agentes por los que actor es parte: él y, si es un agente, quien responde por él y quien le dio una
// credencial que sigue viva en at. De un nombre sin cuenta cuentan él, su sesión y la cuenta vinculada.
func actorsOf(ctx context.Context, q store.Querier, p conv.Project, actor conv.Actor, at time.Time) ([]authz.Actor, error) {
	var err error
	var who []authz.Actor
	account := actor.UserID
	if account == nil {
		who = append(who, authz.Actor{Handle: actor.Name})
		if root, _, sub := strings.Cut(actor.Name, "/"); sub {
			who = append(who, authz.Actor{Handle: root})
		}
		if account, err = autoria.CuentaDeNombre(ctx, q, p.OrgID, actor.Name, ""); err != nil {
			return nil, err
		}
	}
	if account != nil {
		u, err := q.GetUser(ctx, *account)
		if err != nil {
			return nil, err
		}
		who = append(who, authz.ActorOf(u))
		if u.Kind == "agent" {
			live := approvals.SpanOf(at.UnixMilli(), at.UnixMilli())
			ids, err := q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: live.From, Until: live.To})
			if err != nil {
				return nil, err
			}
			if u.ResponsibleUserID != nil {
				ids = append(ids, *u.ResponsibleUserID)
			}
			for _, id := range ids {
				person, err := q.GetUser(ctx, id)
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				} else if err != nil {
					return nil, err
				}
				who = append(who, authz.ActorOf(person))
			}
		}
	}
	return who, nil
}
