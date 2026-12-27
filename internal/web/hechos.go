package web

// Lo hecho con el proyecto fuera del código (internal/hechos), en el Enjambre: solo para miembros.

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/hechos"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// maxFacts es cuántos se enseñan, del último hacia atrás.
const maxFacts = 20

func (s *Server) projectFacts(ctx context.Context, p store.Project) []vbase.FactVM {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT title, data, created_at FROM events WHERE project_id = $1 AND kind = ANY($2) AND (kind NOT LIKE 'wiki.%' OR jighub_asunto_abierto(project_id, 'wiki')) ORDER BY id DESC LIMIT $3`,
		p.ID, hechos.Kinds, maxFacts)
	if err != nil {
		slog.WarnContext(ctx, "enjambre: no se pudo leer lo hecho con el proyecto", "error", err)
		return nil
	}
	type row struct {
		Title string    `json:"-"`
		Data  []byte    `json:"-"`
		At    time.Time `json:"-"`
	}
	var read []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.Title, &x.Data, &x.At); err != nil {
			slog.WarnContext(ctx, "enjambre: no se pudo leer lo hecho con el proyecto", "error", err)
			break
		}
		read = append(read, x)
	}
	rows.Close() // antes de buscar las cuentas: no se piden dos conexiones a la vez

	type accounts struct {
		Actor       uuid.UUID `json:"actor_id"`
		Responsible uuid.UUID `json:"responsible_id"`
	}
	data := make([]accounts, len(read))
	var ids []uuid.UUID
	for i, x := range read {
		_ = json.Unmarshal(x.Data, &data[i])
		for _, id := range []uuid.UUID{data[i].Actor, data[i].Responsible} {
			if id != uuid.Nil && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	users := make([]store.User, len(ids))
	reads := make([]func(context.Context) error, len(ids))
	for i, id := range ids {
		reads[i] = func(ctx context.Context) error {
			users[i], _ = s.q.GetUser(ctx, id) // la que no se lea sale sin nombre
			return nil
		}
	}
	_ = db.Juntas(ctx, reads...)
	seen := map[string]store.User{}
	for i, id := range ids {
		seen[id.String()] = users[i]
	}
	out := make([]vbase.FactVM, 0, len(read))
	for i, x := range read {
		out = append(out, s.factVM(ctx, seen, x.Title, data[i].Actor, data[i].Responsible, x.At))
	}
	return out
}

// factVM resuelve las cuentas de un hecho: de ellas solo se guarda el id, y el nombre es el de ahora.
func (s *Server) factVM(ctx context.Context, seen map[string]store.User, title string, actor, responsible uuid.UUID, at time.Time) vbase.FactVM {
	account := func(id uuid.UUID) store.User {
		u, known := seen[id.String()]
		if !known && id != uuid.Nil {
			u, _ = s.q.GetUser(ctx, id)
			seen[id.String()] = u
		}
		return u
	}
	who := account(actor)
	return vbase.FactVM{Title: hechos.Traducir(ctx, title), Actor: who.Handle, Agent: who.Kind == "agent", Responsible: account(responsible).Handle, At: at}
}
