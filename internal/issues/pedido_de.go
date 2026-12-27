package issues

// De qué pedido es cada cosa, para muchas a la vez y con las mismas consultas sean las que sean: el de arriba de su árbol de
// sub-issues y, si un cambio no es de ninguno, el pedido automático en que cae (pedido_auto.go). Valen las reglas de siempre:
// ofIssue dice de qué issue es un cambio y groupLands cómo se agrupan.

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// About es algo de lo que se quiere saber el pedido: el issue al que apunta o el @N.
type About struct {
	Project uuid.UUID
	Issue   int
	Change  uint64
}

// Readable es un proyecto que quien mira puede leer.
type Readable struct {
	conv.Project
	IssuesOff bool
}

// RequestRef es un pedido: el de un issue (Issue) o uno automático (Change, su primer @N).
type RequestRef struct {
	ProjectID uuid.UUID
	Issue     int
	Change    uint64
	Title     string
}

// RequestsOf contesta, por posición, el pedido de cada cosa; nil si no es de ninguno. readable son los proyectos que quien
// mira puede leer: a los demás no se sube ni se enseña nada suyo.
func RequestsOf(ctx context.Context, q store.Querier, readable map[uuid.UUID]Readable, things []About) ([]*RequestRef, error) {
	out := make([]*RequestRef, len(things))
	candidates, err := issuesOfThings(ctx, q, readable, things)
	if err != nil {
		return nil, err
	}
	var projects, all []uuid.UUID
	var numbers []int32
	for id, p := range readable {
		if !p.IssuesOff {
			all = append(all, id)
		}
	}
	for _, list := range candidates {
		for _, k := range list {
			projects, numbers = append(projects, k.project), append(numbers, int32(k.number))
		}
	}
	if len(numbers) > 0 {
		slices.Sort(numbers)
		found, err := q.RequestRoots(ctx, store.RequestRootsParams{ProjectIds: projects, Numbers: slices.Compact(numbers), Readable: all, MaxDepth: MaxDepth})
		if err != nil {
			return nil, err
		}
		roots := map[issueKey]*RequestRef{}
		for _, r := range found {
			roots[issueKey{r.ProjectID, int(r.Number)}] = &RequestRef{ProjectID: r.RootProjectID, Issue: int(r.RootNumber), Title: r.RootTitle}
		}
		for i, list := range candidates {
			for _, k := range list {
				if out[i] = roots[k]; out[i] != nil {
					break
				}
			}
		}
	}
	return out, autoRequestsOf(ctx, q, readable, things, out)
}

// issuesOfThings son, de cada cosa, los issues de los que puede ser, el que manda primero: el suyo o, de un @N, los que dice
// arreglar y después los que nombra su tarea de jig (ofIssue).
func issuesOfThings(ctx context.Context, q store.Querier, readable map[uuid.UUID]Readable, things []About) ([][]issueKey, error) {
	shown := func(id uuid.UUID) bool { p, ok := readable[id]; return ok && !p.IssuesOff }
	out := make([][]issueKey, len(things))
	asked := map[costChange][]int{}
	var projects []uuid.UUID
	var txs []int64
	for i, t := range things {
		switch {
		case t.Issue > 0:
			if shown(t.Project) {
				out[i] = []issueKey{{t.Project, t.Issue}}
			}
		case t.Change > 0:
			k := costChange{t.Project, int64(t.Change)}
			asked[k] = append(asked[k], i)
			projects, txs = append(projects, k.project), append(txs, k.tx)
		}
	}
	if len(asked) == 0 {
		return out, nil
	}
	links, err := q.LinksOfChanges(ctx, store.LinksOfChangesParams{ProjectIds: projects, Txs: txs})
	if err != nil {
		return nil, err
	}
	texts := map[uuid.UUID][]string{}
	for _, l := range links {
		texts[l.IssueProjectID] = append(texts[l.IssueProjectID], l.Task)
	}
	old := map[uuid.UUID]Antes{}
	for id, t := range texts {
		if p, ok := readable[id]; ok {
			if old[id], err = formerNames(ctx, q, p.Project, t...); err != nil {
				return nil, err
			}
		}
	}
	// Los que dice arreglar van delante de los que solo nombra la tarea.
	slices.SortStableFunc(links, func(a, b store.LinksOfChangesRow) int {
		return cmp.Compare(claimRank(a.Rel, a.NotClosed), claimRank(b.Rel, b.NotClosed))
	})
	for _, l := range links {
		if !shown(l.IssueProjectID) ||
			!ofIssue(l.Rel, l.NotClosed, l.Task, int(l.IssueNumber), l.ProjectID == l.IssueProjectID, readable[l.IssueProjectID].Project, old[l.IssueProjectID]) {
			continue
		}
		for _, i := range asked[costChange{l.ProjectID, l.Tx}] {
			out[i] = append(out[i], issueKey{l.IssueProjectID, int(l.IssueNumber)})
		}
	}
	return out, nil
}

func claimRank(rel, notClosed string) int {
	if landClaims(rel, notClosed) {
		return 0
	}
	return 1
}

// autoRequestsOf pone el pedido automático a los @N que no son de ningún issue: el mismo grupo que daría AutoRequests, leyendo
// solo lo de quienes los entraron.
func autoRequestsOf(ctx context.Context, q store.Querier, readable map[uuid.UUID]Readable, things []About, out []*RequestRef) error {
	asked := map[costChange][]int{}
	var projects []uuid.UUID
	var txs []int64
	for i, t := range things {
		if _, ok := readable[t.Project]; ok && out[i] == nil && t.Change > 0 {
			k := costChange{t.Project, int64(t.Change)}
			asked[k] = append(asked[k], i)
			txs = append(txs, k.tx)
			if !slices.Contains(projects, t.Project) {
				projects = append(projects, t.Project)
			}
		}
	}
	if len(asked) == 0 {
		return nil
	}
	rows, err := q.LandsOfAuthorsIn(ctx, store.LandsOfAuthorsInParams{ProjectIds: projects, Txs: txs, MaxRows: autoRequestWindow})
	if err != nil {
		return err
	}
	lands := map[uuid.UUID][]store.AutoRequestLandsRow{}
	for _, r := range rows {
		lands[r.ProjectID] = append(lands[r.ProjectID], store.AutoRequestLandsRow{Tx: r.Tx, Agent: r.Agent, Human: r.Human, Motive: r.Motive,
			Task: r.Task, LandedAt: r.LandedAt, Declared: r.Declared})
	}
	for id, list := range lands {
		for _, g := range groupLands(readable[id].Project, list) {
			ref := &RequestRef{ProjectID: id, Change: g.ID, Title: g.Title}
			for _, c := range g.Changes {
				for _, i := range asked[costChange{id, int64(c.Tx)}] {
					out[i] = ref
				}
			}
		}
	}
	return nil
}
