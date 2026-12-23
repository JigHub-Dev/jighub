package community

// La cola de lo que llega de fuera (docs/diseno/COMUNIDAD.md §9, avisos por excepción): los issues, discusiones y propuestas
// abiertos por cuentas sin rol en el proyecto, juntos para revisarlos y cerrarlos de una vez. Aquí se lista; cerrar pasa por las
// reglas de cada cosa, en la capa que atiende la petición.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// OutsideScan es cuántas cosas abiertas de cada clase se miran, las más recientes.
const OutsideScan = 300

// MaxOutsideClose es cuántas se cierran de una vez.
const MaxOutsideClose = 100

// OutsideItem es una cosa abierta por alguien de fuera.
type OutsideItem struct {
	Number    int
	Title     string
	Author    string
	Agent     bool
	CreatedAt time.Time
}

// OutsideQueue es la cola, por clase. More: hay más cosas abiertas de las que se miran.
type OutsideQueue struct {
	Issues, Discussions, Proposals []OutsideItem
	More                           bool
}

type outsideRow struct {
	number int32
	title  string
	at     time.Time
	author uuid.UUID
}

// Outside es lo abierto en el proyecto por cuentas sin rol en él.
func (s *Service) Outside(ctx context.Context, p store.Project) (OutsideQueue, error) {
	var out OutsideQueue
	authors := map[uuid.UUID]*OutsideItem{} // nil: es del proyecto
	keep := func(rows []outsideRow) ([]OutsideItem, error) {
		if len(rows) >= OutsideScan {
			out.More = true
		}
		var items []OutsideItem
		for _, r := range rows {
			who, seen := authors[r.author]
			if !seen {
				u, err := s.q.GetUser(ctx, r.author)
				if err != nil {
					return nil, err
				}
				if member, maintainer := s.accessOf(ctx, u, p); !member && !maintainer {
					who = &OutsideItem{Author: u.Handle, Agent: u.Kind == "agent"}
				}
				authors[r.author] = who
			}
			if who == nil {
				continue
			}
			items = append(items, OutsideItem{Number: int(r.number), Title: r.title, Author: who.Author, Agent: who.Agent, CreatedAt: r.at})
		}
		return items, nil
	}

	issues, err := s.q.ListOpenIssuesForOutside(ctx, store.ListOpenIssuesForOutsideParams{ProjectID: p.ID, Most: OutsideScan})
	if err != nil {
		return out, err
	}
	rows := make([]outsideRow, len(issues))
	for i, r := range issues {
		rows[i] = outsideRow{r.Number, r.Title, r.CreatedAt.Time, r.AuthorID}
	}
	if out.Issues, err = keep(rows); err != nil {
		return out, err
	}

	discussions, err := s.q.ListOpenDiscussionsForOutside(ctx, store.ListOpenDiscussionsForOutsideParams{ProjectID: p.ID, Most: OutsideScan})
	if err != nil {
		return out, err
	}
	if !p.DiscussionsOn { // apagadas no salen
		discussions = nil
	}
	rows = make([]outsideRow, len(discussions))
	for i, r := range discussions {
		rows[i] = outsideRow{r.Number, r.Title, r.CreatedAt.Time, r.AuthorID}
	}
	if out.Discussions, err = keep(rows); err != nil {
		return out, err
	}

	proposals, err := s.q.ListOpenProposalsForOutside(ctx, store.ListOpenProposalsForOutsideParams{ProjectID: p.ID, Most: OutsideScan})
	if err != nil {
		return out, err
	}
	rows = make([]outsideRow, len(proposals))
	for i, r := range proposals {
		rows[i] = outsideRow{r.Number, r.Title, r.CreatedAt.Time, r.AuthorID}
	}
	out.Proposals, err = keep(rows)
	return out, err
}

// Has dice si la cola tiene ese número en esa lista.
func (OutsideQueue) Has(list []OutsideItem, number int) bool {
	for _, x := range list {
		if x.Number == number {
			return true
		}
	}
	return false
}

// CloseOutsideDiscussion cierra con motivo la discusión abierta de otra persona. Quien llama ya comprobó que by la modera.
func (s *Service) CloseOutsideDiscussion(ctx context.Context, p store.Project, by uuid.UUID, number int, reason string) error {
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	why, original, err := s.CheckCloseReason(ctx, d, reason, 0, true)
	if err != nil {
		return err
	}
	_, err = s.q.SetDiscussionState(ctx, store.SetDiscussionStateParams{ProjectID: d.ProjectID, Number: d.Number, State: "cerrada", By: by, Reason: why, DuplicateOf: original})
	return err
}
