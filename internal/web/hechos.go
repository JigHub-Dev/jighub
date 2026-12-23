package web

// Lo hecho con el proyecto fuera del código (internal/hechos), en el Enjambre y en Actividad: solo para miembros.

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/hechos"
	"jighub/internal/store"
)

// maxFacts es cuántos se enseñan, del último hacia atrás.
const maxFacts = 20

// FactVM es un renglón: qué pasó, quién fue y, si fue un agente, quién responde por él.
type FactVM struct {
	Title       string
	Actor       string
	Agent       bool
	Responsible string
	At          time.Time
}

func (s *Server) projectFacts(ctx context.Context, p store.Project) []FactVM {
	rows, err := s.pool.Query(ctx, `SELECT title, data, created_at FROM events WHERE project_id = $1 AND kind = ANY($2) AND (kind NOT LIKE 'wiki.%' OR jighub_asunto_abierto(project_id, 'wiki')) ORDER BY id DESC LIMIT $3`,
		p.ID, hechos.Kinds, maxFacts)
	if err != nil {
		slog.WarnContext(ctx, "enjambre: no se pudo leer lo hecho con el proyecto", "error", err)
		return nil
	}
	type row struct {
		title string
		data  []byte
		at    time.Time
	}
	var read []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.title, &x.data, &x.at); err != nil {
			slog.WarnContext(ctx, "enjambre: no se pudo leer lo hecho con el proyecto", "error", err)
			break
		}
		read = append(read, x)
	}
	rows.Close() // antes de buscar las cuentas: no se piden dos conexiones a la vez

	seen := map[string]store.User{}
	out := make([]FactVM, 0, len(read))
	for _, x := range read {
		var data struct {
			Actor       uuid.UUID `json:"actor_id"`
			Responsible uuid.UUID `json:"responsible_id"`
		}
		_ = json.Unmarshal(x.data, &data)
		out = append(out, s.factVM(ctx, seen, x.title, data.Actor, data.Responsible, x.at))
	}
	return out
}

// factVM resuelve las cuentas de un hecho: de ellas solo se guarda el id, y el nombre es el de ahora.
func (s *Server) factVM(ctx context.Context, seen map[string]store.User, title string, actor, responsible uuid.UUID, at time.Time) FactVM {
	account := func(id uuid.UUID) store.User {
		u, known := seen[id.String()]
		if !known && id != uuid.Nil {
			u, _ = s.q.GetUser(ctx, id)
			seen[id.String()] = u
		}
		return u
	}
	who := account(actor)
	return FactVM{Title: title, Actor: who.Handle, Agent: who.Kind == "agent", Responsible: account(responsible).Handle, At: at}
}
