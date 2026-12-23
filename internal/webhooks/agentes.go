package webhooks

// Un agente no usa un webhook de organización para sacar lo que no puede ver (docs/WEBHOOKS.md). Crearlo o redirigirlo le pide
// ver hoy todos los proyectos de la organización y lo apunta en agent_authors; desde entonces cada entrega se comprueba otra
// vez, así que un proyecto nuevo o vuelto privado, o un acceso que el agente pierde, deja de salir sin tocar nada. El límite se
// quita cuando una persona escribe otra vez el destino.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// ErrAgentSight: el agente pide crear o redirigir un webhook de organización que recibiría lo que no puede ver. No nombra los
// proyectos: decir cuáles son ya sería enseñarlos.
var ErrAgentSight = errors.New("este webhook de organización recibiría lo de algún proyecto que este agente no puede ver: dale acceso a todos los proyectos de la organización o pídele a una persona dueña que lo haga")

// errAgentBlind es lo que queda en el historial de una entrega que esperaba cuando el agente dejó de ver su proyecto.
const errAgentBlind = "no se envía: el webhook lo creó o cambió un agente que no puede ver este proyecto"

// actingAgent es el agente que hace la petición; uuid.Nil si es una persona o el propio jighub.
func actingAgent(ctx context.Context) uuid.UUID {
	who, ok := authz.ActorFrom(ctx)
	if !ok || who.Kind != "agent" {
		return uuid.Nil
	}
	return who.ID
}

// actingPerson dice si la petición es de una persona.
func actingPerson(ctx context.Context) bool {
	who, ok := authz.ActorFrom(ctx)
	return ok && who.IsHuman()
}

func withAgent(list []uuid.UUID, agent uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID{}, list...)
	if !slices.Contains(out, agent) {
		out = append(out, agent)
	}
	return out
}

// sight responde, recordando lo ya preguntado, si todos esos agentes ven el proyecto de un evento de ese tipo.
type sight struct {
	s      *Service
	agents []uuid.UUID
	seen   map[sightKey]bool
}

type sightKey struct {
	project uuid.UUID
	land    bool
}

func (s *Service) sightOf(agents ...uuid.UUID) *sight {
	return &sight{s: s, agents: agents, seen: map[sightKey]bool{}}
}

func (v *sight) sees(ctx context.Context, project *uuid.UUID, typ string) (bool, error) {
	if typ == Ping {
		return true, nil // no lleva nada de ningún proyecto
	}
	if project == nil { // sin saber de qué proyecto es, no sale
		return false, nil
	}
	k := sightKey{*project, NeedsLand(typ)}
	if ok, done := v.seen[k]; done {
		return ok, nil
	}
	p, err := v.s.q.GetProjectByID(ctx, *project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	az, all := authz.New(v.s.q), true
	for _, agent := range v.agents {
		ok, err := az.AgentSees(ctx, agent, p, k.land)
		if err != nil {
			return false, err
		}
		if !ok {
			all = false
			break
		}
	}
	v.seen[k] = all
	return all, nil
}

// passes dice si algo de ese proyecto puede salir por w: en un webhook de organización que creó o redirigió un agente, solo si
// todos los agentes apuntados lo ven hoy.
func (s *Service) passes(ctx context.Context, w store.Webhook, project *uuid.UUID, typ string) (bool, error) {
	if w.ProjectID != nil || len(w.AgentAuthors) == 0 {
		return true, nil
	}
	return s.sightOf(w.AgentAuthors...).sees(ctx, project, typ)
}

// mayAim: si quien actúa es un agente y el webhook es de organización, tiene que ver hoy todo lo que recibiría con esos
// eventos. Devuelve el agente que hay que apuntar, uuid.Nil si no toca.
func (s *Service) mayAim(ctx context.Context, org uuid.UUID, project *uuid.UUID, events []string) (uuid.UUID, error) {
	agent := actingAgent(ctx)
	if agent == uuid.Nil || project != nil {
		return uuid.Nil, nil
	}
	projects, err := s.q.ListProjectsForOrgHooks(ctx, org)
	if err != nil {
		return uuid.Nil, err
	}
	land := slices.ContainsFunc(events, NeedsLand)
	az := authz.New(s.q)
	for _, p := range projects {
		ok, err := az.AgentSees(ctx, agent, p, land)
		if err != nil {
			return uuid.Nil, err
		}
		if !ok {
			return uuid.Nil, ErrAgentSight
		}
	}
	return agent, nil
}

// loosens dice si un filtro (vacío: pasa todo) deja pasar con next algo que con old no.
func loosens(old, next []string, same func(string, string) bool) bool {
	if len(old) == 0 {
		return false
	}
	return len(next) == 0 || slices.ContainsFunc(next, func(n string) bool {
		return !slices.ContainsFunc(old, func(o string) bool { return same(o, n) })
	})
}

// widens dice si la edición hace salir más, u otra cosa, que antes: formato, plantilla, eventos o filtros de etiqueta, ruta y tronco.
func widens(old store.Webhook, in Input) bool {
	if in.Format != old.Format || in.Template != old.BodyTemplate {
		return true
	}
	for _, e := range in.Events {
		if !slices.Contains(old.Events, e) && (e == Wildcard || !Matches(old.Events, e)) {
			return true
		}
	}
	same := func(a, b string) bool { return a == b }
	return loosens(old.Labels, in.Labels, strings.EqualFold) || loosens(old.Paths, in.Paths, same) || loosens(old.Trunks, in.Trunks, same)
}

// redirects dice si el cambio manda a otro destino. old va abierto y rawToken es el de Telegram tal como llegó.
func redirects(old store.Webhook, in Input, rawToken string) bool {
	wasTelegram, toTelegram := old.Format == FormatTelegram, in.Format == FormatTelegram
	return wasTelegram != toTelegram || !toTelegram && in.URL != old.Url || toTelegram && (rawToken != "" || in.Chat != old.TelegramChat)
}

// aim decide quién queda apuntado tras editar old hacia in (ya limpio). rawURL y rawToken son lo que se escribió. Devuelve
// ErrAgentSight si un agente redirige hacia lo que no puede ver.
func (s *Service) aim(ctx context.Context, old store.Webhook, in Input, rawURL, rawToken string) ([]uuid.UUID, error) {
	agents := append([]uuid.UUID{}, old.AgentAuthors...)
	if old.ProjectID != nil {
		return agents, nil
	}
	wasTelegram, toTelegram := old.Format == FormatTelegram, in.Format == FormatTelegram
	// Un destino escrito entero: en Telegram lo es el token del bot; el chat solo no cambia quién lee con él.
	written := wasTelegram != toTelegram || toTelegram && rawToken != "" || !toTelegram && rawURL != "" && rawURL != MaskURL(old.Url)
	moved := redirects(old, in, rawToken)
	if actingAgent(ctx) == uuid.Nil {
		if written && actingPerson(ctx) {
			return []uuid.UUID{}, nil
		}
		return agents, nil
	}
	if !moved && !widens(old, in) {
		return agents, nil
	}
	agent, err := s.mayAim(ctx, old.OrgID, old.ProjectID, in.Events)
	if err != nil {
		return nil, err
	}
	if moved && written { // el destino es ahora entero suyo: lo que apuntaron los anteriores ya no cuenta
		return []uuid.UUID{agent}, nil
	}
	return withAgent(agents, agent), nil
}
