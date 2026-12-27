// Package parada dice si un proyecto o un agente están parados (docs/diseno/PARAR-EL-ENJAMBRE.md). Parado, un agente lee y
// pregunta, pero no toma de la cola, no entra cambios, no propone ni lanza. Es un freno más de la puerta de entrada
// (tokens.Freno), como los topes, el horario y el presupuesto. Quién para y reanuda lo decide internal/accounts.
package parada

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Code es el código de error de la API para un agente parado, el mismo que el de un tope.
const Code = "agent_stopped"

// Stopped es el rechazo. Reason dice qué está parado, por qué y quién lo reanuda.
type Stopped struct{ Reason string }

func (s *Stopped) Error() string { return s.Reason }

func maintenance(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "parar el enjambre: se comprueba aunque quien pide no vea la organización") // idioma: no (va al registro)
}

const can = " Puedes leer y preguntar; no tomar de la cola, entrar cambios, proponer ni lanzar." // idioma: no (lo lee el agente por la API)

func because(reason string) string {
	reason = claves.Redact(reason)
	if reason == "" {
		return ""
	}
	return " Motivo: " + reason + "." // idioma: no (lo lee el agente por la API)
}

// ProjectReason es la frase que lee un agente en un proyecto parado.
func ProjectReason(reason string) string {
	return "El enjambre de este proyecto está parado." + because(reason) + can + " Lo reanuda una persona en la web, en la pantalla Enjambre." // idioma: no (lo lee el agente por la API)
}

// AgentReason es la frase que lee un agente al que paró quien responde por él.
func AgentReason(reason string) string {
	return "Quien responde por este agente lo ha parado." + because(reason) + can + " Lo reanuda una persona en la web, en la página del agente." // idioma: no (lo lee el agente por la API)
}

// Project devuelve *Stopped si el proyecto está parado.
func Project(ctx context.Context, q store.Querier, project uuid.UUID) error {
	h, err := q.GetProjectHalt(maintenance(ctx), project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &Stopped{Reason: ProjectReason(h.Reason)}
}

// Agent devuelve *Stopped si a esa cuenta, que es un agente, la pararon.
func Agent(ctx context.Context, q store.Querier, account uuid.UUID) error {
	u, err := q.GetUser(ctx, account)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || u.Kind != "agent" || !u.HaltedAt.Valid {
		return err
	}
	return &Stopped{Reason: AgentReason(u.HaltReason)}
}

// Check devuelve *Stopped si el proyecto o el agente están parados. Con agent nil (quien pide con el token de una persona
// dando un nombre sin cuenta) solo mira el proyecto.
func Check(ctx context.Context, q store.Querier, project uuid.UUID, agent *uuid.UUID) error {
	if agent != nil {
		if err := Agent(ctx, q, *agent); err != nil {
			return err
		}
	}
	return Project(ctx, q, project)
}

// Freno es la regla de la puerta de entrada (tokens.Exchanger.Frenos): sin `land` en ningún tronco, tampoco los de propuestas.
func Freno(q store.Querier) tokens.Freno {
	return func(ctx context.Context, actor authz.Actor, p store.Project, _ time.Time) (*tokens.Veto, error) {
		if actor.Kind != "agent" {
			return nil, nil
		}
		err := Check(ctx, q, p.ID, &actor.ID)
		var stopped *Stopped
		if errors.As(err, &stopped) {
			return &tokens.Veto{Motivo: stopped.Reason}, nil
		}
		return nil, err
	}
}
