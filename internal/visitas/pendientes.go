package visitas

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Pending es una conversación ya visitada con comentarios nuevos.
type Pending struct {
	Kind   string // issue, proposal o discussion
	Number int
	New    int
	LastAt time.Time
}

// MaxUnread es cuántas conversaciones con novedades se leen de una vez (el LIMIT de ListUnseenConversations).
const MaxUnread = 200

// Unread son las conversaciones de un proyecto con novedades, la más reciente primero (hasta MaxUnread). hiddenToo: quien
// mira modera, y también salen las discusiones ocultas.
func (s *Service) Unread(ctx context.Context, project, user uuid.UUID, hiddenToo bool) ([]Pending, error) {
	rows, err := s.q.ListUnseenConversations(ctx, store.ListUnseenConversationsParams{Viewer: user, ProjectID: project, HiddenToo: hiddenToo})
	if err != nil {
		return nil, err
	}
	out := make([]Pending, 0, len(rows))
	for _, r := range rows {
		n, err := strconv.Atoi(r.SubjectKey)
		if err != nil {
			continue // lo que no va por número no sale en ninguna lista
		}
		out = append(out, Pending{Kind: r.SubjectKind, Number: n, New: int(r.NewComments), LastAt: r.LastAt.Time})
	}
	return out, nil
}

// ByNumber son los comentarios nuevos por número de las conversaciones de un tipo.
func ByNumber(all []Pending, kind string) map[int]int {
	out := map[int]int{}
	for _, p := range all {
		if p.Kind == kind {
			out[p.Number] = p.New
		}
	}
	return out
}
