package webhooks

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// «contributor.new»: alguien escribe o abre por primera vez algo en un proyecto en el que no tiene rol ni trabajo aceptado, la
// misma regla que la palabra «Primera vez» junto a su nombre. No lleva texto: quien lo quiera lo pide por su ruta.

// Newcomers lo cumple community.Service. opening dice que se acaba de abrir el sujeto (no solo de comentarlo).
type Newcomers interface {
	JustArrived(ctx context.Context, viewer authz.Actor, p store.Project, kind, key string, opening bool) (bool, error)
}

// arrivalSpace separa el identificador del evento, uno por proyecto y cuenta: no sale dos veces.
var arrivalSpace = uuid.MustParse("6a1f4c0e-9d1b-5c55-9a3e-2f0b7d4c1e90")

// Arrived mira si quien acaba de abrir un issue es nuevo en el proyecto (lo demás entra por Hook).
func (b Bridge) Arrived(ctx context.Context, projectID uuid.UUID, actor conv.Actor, number int) {
	if b.Newcomers == nil || actor.UserID == nil {
		return
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	org, p, ok := b.project(ctx, projectID)
	if !ok {
		return
	}
	key := strconv.Itoa(number)
	b.arrived(ctx, org, p, actor, "issue", key, b.S.ProjectURL(org, p, "/issues/"+key), true)
}

func (b Bridge) arrived(ctx context.Context, org store.Organization, p store.Project, actor conv.Actor, kind, key, link string, opening bool) {
	if b.Newcomers == nil || actor.UserID == nil {
		return
	}
	u, err := b.S.q.GetUser(ctx, *actor.UserID)
	if err != nil {
		return
	}
	is, err := b.Newcomers.JustArrived(ctx, authz.ActorOf(u), p, kind, key, opening)
	if err != nil {
		slog.WarnContext(ctx, "webhooks: no se pudo saber si es nuevo en el proyecto", "proyecto", p.Slug, "error", err)
		return
	}
	if !is {
		return
	}
	ev := Event{ID: uuid.NewSHA1(arrivalSpace, []byte(p.ID.String()+":"+u.ID.String())), Org: org, Project: p, Type: ContributorNew,
		Actor: actor.Name, Data: map[string]any{"subject": map[string]any{"kind": kind, "key": key}, "url": link}}
	b.record(ctx, ev, actor.UserID, 0)
	b.S.Emit(ctx, ev)
	if opening && b.Greet != nil {
		b.Greet(ctx, org, p, u.ID, kind, key)
	}
}
