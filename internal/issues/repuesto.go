package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Lo repuesto (docs/diseno/COLA-DE-AGENTES.md, «Vuelve solo»): un arreglo revertido vuelve a estar puesto si se revierte la
// reversión o si entra otro `fixes` del issue después. Las dos cosas pueden llegar antes o después de mirar la reversión.

// revertState dice cómo quedó un cambio que alguna vez se revirtió.
type revertState struct {
	by   int64 // la reversión en pie que lo quita; 0: está puesto, porque las suyas se revirtieron
	last int64 // el último @N de su cadena de reversiones
}

// revertStates sigue las reversiones y las reversiones de ellas. Solo trae los cambios de txs que tienen alguna.
func (s *Service) revertStates(ctx context.Context, p conv.Project, txs []int64) (map[int64]revertState, error) {
	of := map[int64][]int64{}
	for level := txs; len(level) > 0; {
		rows, err := s.q.RevertsOf(ctx, store.RevertsOfParams{ProjectID: p.ID, Column2: level})
		if err != nil {
			return nil, err
		}
		level = nil
		for _, r := range rows {
			if r.OfTx != nil && r.Tx > *r.OfTx { // una reversión es posterior a lo que deshace: así el recorrido acaba
				of[*r.OfTx] = append(of[*r.OfTx], r.Tx)
				level = append(level, r.Tx)
			}
		}
	}
	return revertStatesFrom(of, txs), nil
}

// revertStatesOf es revertStates de varios proyectos a la vez: una consulta por cada nivel de reversiones, sean cuantos sean.
func (s *Service) revertStatesOf(ctx context.Context, txs map[uuid.UUID][]int64) (map[uuid.UUID]map[int64]revertState, error) {
	of := map[uuid.UUID]map[int64][]int64{}
	for level := txs; len(level) > 0; {
		var arg store.RevertsOfProjectsParams
		asked := map[uuid.UUID]map[int64]bool{}
		for id, list := range level {
			arg.ProjectIds = append(arg.ProjectIds, id)
			arg.Txs = append(arg.Txs, list...)
			asked[id] = map[int64]bool{}
			for _, tx := range list {
				asked[id][tx] = true
			}
		}
		rows, err := s.q.RevertsOfProjects(ctx, arg)
		if err != nil {
			return nil, err
		}
		level = map[uuid.UUID][]int64{}
		for _, r := range rows {
			if r.OfTx != nil && r.Tx > *r.OfTx && asked[r.ProjectID][*r.OfTx] {
				if of[r.ProjectID] == nil {
					of[r.ProjectID] = map[int64][]int64{}
				}
				of[r.ProjectID][*r.OfTx] = append(of[r.ProjectID][*r.OfTx], r.Tx)
				level[r.ProjectID] = append(level[r.ProjectID], r.Tx)
			}
		}
	}
	out := map[uuid.UUID]map[int64]revertState{}
	for id, list := range txs {
		out[id] = revertStatesFrom(of[id], list)
	}
	return out, nil
}

// revertStatesFrom es lo que les pasó a txs según of: qué cambios deshacen cada @N.
func revertStatesFrom(of map[int64][]int64, txs []int64) map[int64]revertState {
	var walk func(tx int64) revertState
	walk = func(tx int64) revertState {
		var st revertState
		for _, r := range of[tx] {
			sub := walk(r)
			st.last = max(st.last, r, sub.last)
			if sub.by == 0 && (st.by == 0 || r < st.by) {
				st.by = r
			}
		}
		return st
	}
	out := map[int64]revertState{}
	for _, tx := range txs {
		if st := walk(tx); st.last != 0 {
			out[tx] = st
		}
	}
	return out
}

// standingFix busca otro `fixes` del issue que entró después de la reversión @by, ya le tocó (no cerró nada porque estaba
// cerrado), sigue puesto y lo entró quien puede cerrarlo. nil: no hay. El que espera las pruebas no cuenta.
func (s *Service) standingFix(ctx context.Context, p, target conv.Project, number int, link store.IssueLandLink, by int64) (*store.IssueLandLink, error) {
	rows, err := s.q.LaterFixLinks(ctx, store.LaterFixLinksParams{ProjectID: p.ID, AfterTx: by,
		IssueProjectID: link.IssueProjectID, IssueNumber: link.IssueNumber, MovedProjectID: target.ID, MovedNumber: int32(number)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	txs := make([]int64, 0, len(rows))
	for _, r := range rows {
		txs = append(txs, r.Tx)
	}
	states, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if states[r.Tx].by != 0 {
			continue
		}
		may, err := s.mayClose(ctx, p.ID, uint64(r.Tx), target.ID)
		if err != nil {
			return nil, err
		}
		if may == yes {
			return &r, nil
		}
	}
	return nil, nil
}

// passClosure deja el issue cerrado, ahora por el cambio que repuso el arreglo: revertir ese lo reabre.
func (s *Service) passClosure(ctx context.Context, p, target conv.Project, number int, old, now store.IssueLandLink) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var land *uuid.UUID
		if target.ID != p.ID {
			id := p.ID
			land = &id
		}
		if err := q.MoveIssueClosedBy(ctx, store.MoveIssueClosedByParams{ProjectID: target.ID, Number: int32(number), Tx: now.Tx, LandProjectID: land}); err != nil {
			return err
		}
		if err := q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: now.IssueProjectID, IssueNumber: now.IssueNumber, Tx: now.Tx, Rel: now.Rel, State: "closed"}); err != nil {
			return err
		}
		return q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: old.IssueProjectID, IssueNumber: old.IssueNumber, Tx: old.Tx, Rel: old.Rel, State: "reverted"})
	})
}

// untouched dice si se puede cerrar el issue por un `fixes` cuyo cambio se revirtió y se repuso: sigue abierto y, desde que el
// cambio entró, lo único que lo cerró o reabrió fue esa reversión, y después nadie lo volvió a poner en la cola. Lo hecho a mano
// no se deshace. came: lo había reabierto la reversión.
func (s *Service) untouched(ctx context.Context, land, target conv.Project, number int, link store.IssueLandLink) (came, ok bool, err error) {
	i, err := s.Get(ctx, target, number)
	if errors.Is(err, ErrNotFound) {
		return false, false, nil
	}
	if err != nil || !i.Open() {
		return false, false, err
	}
	sub := Subject(target, number)
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: target.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return false, false, err
	}
	for k := len(events) - 1; k >= 0; k-- {
		e := events[k]
		if e.Kind != "closed" && e.Kind != "reopened" {
			continue
		}
		if e.CreatedAt.Time.Before(link.CreatedAt.Time) {
			break
		}
		var data struct {
			Tx      uint64 `json:"tx"`
			Project string `json:"project"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return false, false, err
		}
		slug := ""
		if target.ID != land.ID {
			slug = land.Slug
		}
		if e.Kind != "reopened" || e.ActorKind != conv.System.Kind || data.Tx != uint64(link.Tx) || data.Project != slug {
			return false, false, nil
		}
		// La cola lo devuelve contando el intento: una fila sin intentos la puso después una persona.
		entry, err := s.q.QueuePeek(ctx, store.QueuePeekParams{IssueID: i.ID, MaxTries: QueueMaxTries})
		if errors.Is(err, pgx.ErrNoRows) {
			return true, true, nil
		}
		if err != nil {
			return false, false, err
		}
		return true, entry.Tries > 0, nil
	}
	return false, true, nil
}

// heldNotice es el aviso a quien tiene un issue cuyo arreglo volvió a quedar puesto.
type heldNotice struct {
	project conv.Project
	number  int
	agent   string
	text    string
}

// restoreReverted devuelve a «pendiente» los `fixes` revertidos que vuelven a estar puestos, para que closePending los cierre
// cuando les toque: mientras esperan @verde, el issue no se reparte. A quien lo tomó para rehacerlo se le quita sin gastar
// intento. Los avisos los manda quien llama, después de cerrar: cerrar da por leídos los de cierre.
func (s *Service) restoreReverted(ctx context.Context, p conv.Project) ([]heldNotice, error) {
	links, err := s.q.RevertedFixLinks(ctx, p.ID)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	txs := make([]int64, 0, len(links))
	for _, l := range links {
		txs = append(txs, l.Tx)
	}
	states, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return nil, err
	}
	var out []heldNotice
	for _, l := range links {
		if states[l.Tx].by != 0 {
			continue
		}
		target, number, err := s.linkTarget(ctx, p, l.IssueProjectID, int(l.IssueNumber))
		if err != nil {
			return out, err
		}
		came, ok, err := s.untouched(ctx, p, target, number, l)
		if err != nil {
			return out, err
		}
		holder, gone := "", ""
		err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
			state := "skipped"
			if ok {
				state = "pending"
				i, err := queueLock(ctx, q, target, number)
				if err != nil {
					return err
				}
				e, err := q.QueueEntry(ctx, i.ID)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				holder = e.Holder
				// Con came, quien lo tiene lo tomó después de reabrirse; sin él puede ser quien hizo el arreglo, y sigue siendo suyo.
				if came && holder != "" {
					if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: i.ID, Reason: "su arreglo volvió a quedar puesto", Now: queueTime(s.Now())}); err != nil {
						return err
					}
					if e.HolderAssigned {
						if gone, err = queueUnassign(ctx, q, target, number, i.ID, holder); err != nil {
							return err
						}
					}
				}
			}
			return q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: l.IssueProjectID, IssueNumber: l.IssueNumber, Tx: l.Tx, Rel: l.Rel, State: state})
		})
		if err != nil {
			return out, err
		}
		s.queueUnassigned(ctx, target, number, conv.System, gone)
		if holder != "" {
			fix := fmt.Sprintf("@%d", l.Tx)
			if target.ID != p.ID {
				fix = "de otro proyecto"
			}
			out = append(out, heldNotice{project: target, number: number, agent: holder,
				text: fmt.Sprintf("#%d: su arreglo %s volvió a quedar puesto. Déjalo, no hace falta rehacerlo.", number, fix)})
		}
	}
	return out, nil
}

// tellHolders manda esos avisos. Lo que hicieron ya está guardado: un fallo se apunta y no deshace nada.
func (s *Service) tellHolders(ctx context.Context, notices []heldNotice) {
	for _, n := range notices {
		if err := s.conv.Notify(ctx, Subject(n.project, n.number), nil, n.agent, "closed", conv.System, n.text); err != nil {
			slog.WarnContext(ctx, "cola: no se pudo avisar a quien lo tenía", "proyecto", n.project.Slug, "issue", n.number, "error", err)
		}
	}
}
