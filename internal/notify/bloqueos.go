package notify

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// El bloqueo personal vale para todo lo que avisa o escribe un correo por algo que hizo otra persona: la conversación
// (internal/conv) pregunta a Silenced y el Hub, a PublishFrom. Quien añada un camino que avise en nombre de alguien pasa por una
// de las dos. Quedan fuera lo de seguridad, la moderación y el trabajo de jig (aprobaciones, incidentes, reversiones), que no
// dependen de que quien avisa sea bienvenido.

// Silenced dice cuáles de las cuentas `to` no quieren saber nada de `from`: bloquearon su cuenta o la de su responsable. El
// bloqueo de una persona vale también para lo que les llega a sus agentes.
func Silenced(ctx context.Context, q store.Querier, from uuid.UUID, to []store.User) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(to) == 0 {
		return out, nil
	}
	blocked := []uuid.UUID{from}
	if me, err := q.GetUser(ctx, from); err == nil {
		blocked = append(blocked, accountRoot(me))
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	byRoot := map[uuid.UUID][]uuid.UUID{}
	var roots []uuid.UUID
	for _, u := range to {
		r := accountRoot(u)
		if _, seen := byRoot[r]; !seen {
			roots = append(roots, r)
		}
		byRoot[r] = append(byRoot[r], u.ID)
	}
	ids, err := q.BlockersAmong(ctx, store.BlockersAmongParams{Blocked: blocked, Blockers: roots})
	if err != nil {
		return nil, err
	}
	for _, root := range ids {
		for _, id := range byRoot[root] {
			out[id] = true
		}
	}
	return out, nil
}

// accountRoot es la cuenta que responde por otra: el responsable de un agente, o la propia. Es la que guarda user_blocks.
func accountRoot(u store.User) uuid.UUID {
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		return *u.ResponsibleUserID
	}
	return u.ID
}

// PublishFrom es Publish de algo que hizo la cuenta `from`: a quien la bloqueó no le llega. El filtro se pone en `Except` antes
// de guardar el evento. Sin `Targets`, los destinatarios posibles son quienes aprueban en el proyecto (KindProposal).
func (h *Hub) PublishFrom(ctx context.Context, from uuid.UUID, ev Event) (bool, error) {
	ids := ev.Targets
	if len(ids) == 0 && ev.Project.ID != uuid.Nil {
		var err error
		if ids, err = h.dir.Approvers(ctx, ev.Project); err != nil {
			return false, err
		}
	}
	var to []store.User
	for _, id := range ids {
		u, err := h.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return false, err
		}
		to = append(to, u)
	}
	silenced, err := Silenced(ctx, h.q, from, to)
	if err != nil {
		return false, err
	}
	for id := range silenced {
		ev.Except = append(ev.Except, id)
	}
	return h.Publish(ctx, ev)
}
