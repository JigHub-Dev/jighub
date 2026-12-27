package automations

// La acción «a la cola de agentes». La cola es trabajo que se le da al enjambre, y eso lo manda una persona: la regla no basta
// con que la creara una, además la etiqueta que la dispara la tiene que haber puesto alguien que hoy pueda ordenar la cola.
// Así la regla no da poder a un agente que etiqueta, ni a quien abre un issue con una plantilla que ya trae la etiqueta.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
)

// ReasonLabeler es el código de una línea del registro que no encoló porque la etiqueta no la puso quien puede.
const ReasonLabeler = "etiquetador"

var errLabeler = errors.New("la etiqueta no la puso una persona que pueda ordenar la cola") // idioma: no (no se enseña: solo se guarda el código ReasonLabeler)

// labelerSQL es quién puso la etiqueta que el issue lleva ahora, si consta que fue una persona: por su entrada en la línea de
// tiempo, o porque el issue nació con ella y lo abrió esa persona.
const labelerSQL = `SELECT la.applied_by FROM issues i
JOIN label_applications la ON la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = i.number::text AND la.label_id = $3
WHERE i.project_id = $1 AND i.number = $2 AND (
    EXISTS (SELECT 1 FROM conv_events e WHERE e.project_id = i.project_id AND e.subject_kind = 'issue' AND e.subject_key = i.number::text
        AND e.kind = 'labeled' AND e.actor_kind = 'user' AND e.actor_name = la.applied_by AND lower(e.data->>'label') = lower($4::text)
        AND e.created_at >= la.applied_at)
    OR i.author_kind = 'user' AND i.author_name = la.applied_by AND la.applied_at <= i.created_at + interval '1 second')`

// enqueue pone el issue en la cola a nombre de quien puso la etiqueta.
func (s *Service) enqueue(ctx context.Context, r Rule, cp conv.Project, number int) error {
	var by string
	err := s.pool.QueryRow(ctx, labelerSQL, cp.ID, number, r.LabelID, r.Label).Scan(&by)
	if errors.Is(err, pgx.ErrNoRows) {
		return errLabeler
	} else if err != nil {
		return err
	}
	u, err := s.q.GetUserByHandle(ctx, by)
	if errors.Is(err, pgx.ErrNoRows) {
		return errLabeler
	} else if err != nil {
		return err
	}
	p, err := s.q.GetProjectByID(ctx, cp.ID)
	if err != nil {
		return err
	}
	if err := s.mayWork(ctx, authz.ActorOf(u), p); errors.Is(err, ErrForbidden) {
		return errLabeler
	} else if err != nil {
		return err
	}
	return s.issues.Enqueue(ctx, cp, number, u.ID, r.Priority)
}
