package issues

// Qué cambios son de un pedido. Un pedido es un issue con sus sub-issues de todos los niveles: no tiene tabla propia. Esta es
// la única lista de sus cambios; la usan la lectura del pedido, «dar por visto» y lo que actúe sobre el pedido entero.

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

// PedidoRef nombra una tarea de un pedido. Project es el slug de su proyecto, vacío si es el del pedido.
type PedidoRef struct {
	ProjectID uuid.UUID
	Project   string
	Number    int
}

// PedidoChange es un cambio @N de un pedido.
type PedidoChange struct {
	Project     conv.Project // el proyecto del cambio: el @N es de su numeración
	JigdProject string       // su nombre en jig
	Tx          uint64
	Agent       string
	Human       string
	Motive      string // el título del mensaje
	Task        string
	At          time.Time
	RevertedBy  uint64 // la reversión que sigue puesta, del mismo proyecto; 0 si el cambio sigue puesto
	RevertedAt  time.Time
	Declared    bool        // subido desde otro jig: aquí no se probó
	Claims      bool        // dice arreglar alguna de las tareas (`fixes`); si no, solo la nombra la tarea de jig
	Issues      []PedidoRef // las tareas del pedido de las que es
	Shared      bool        // además es de un issue de fuera del pedido: actuar sobre el cambio le alcanza
	Seen        bool        // quien mira lo dio por visto, con su reversión si la tiene. Solo lo pone Pedido
	Concern     bool        // sigue puesto y tiene un reparo abierto. Solo lo pone Pedido

	// fixing dice, de cada tarea que este cambio dice arreglar, si aún no la cerró (fixPending) o no pudo (fixRefused).
	fixing map[issueKey]string
}

const (
	fixPending = "pending"
	fixRefused = "refused"
)

// Standing dice si el cambio sigue puesto.
func (c PedidoChange) Standing() bool { return c.RevertedBy == 0 }

// PedidoChanges son los cambios de un pedido, del más antiguo al más nuevo, con el issue y su árbol, que ya hubo que leer.
type PedidoChanges struct {
	Root    Issue
	Tree    Tree
	Changes []PedidoChange
	// Truncated: el árbol o los enlaces pasan de lo que se lee de una vez y la lista se queda corta.
	Truncated bool
}

// ofIssue dice si un enlace hace que el cambio sea del issue: dice arreglarlo, o la tarea de jig de un cambio del mismo
// proyecto lo nombra. Una mención suelta en el motivo no basta. Es la regla de «cuánto costó» (coste.go).
func ofIssue(rel, notClosed, task string, number int, sameProject bool, p conv.Project, old Antes) bool {
	return landClaims(rel, notClosed) || sameProject && taskNames(task, number, p, old)
}

// PedidoNames aplica la misma regla a un cambio leído de jig que aún no tiene enlaces: si es del issue #number de p por lo que
// dicen su motivo y sus notas (text) o su tarea de jig, y si además dice arreglarlo.
func PedidoNames(p conv.Project, text, task string, number int) (of, claims bool) {
	for _, m := range Mentions(text, p.Slug, p.OrgSlug) {
		claims = claims || m.Project == "" && m.Number == number && m.Fixes
	}
	return claims || taskNames(task, number, p, Antes{}), claims
}

// PedidoChanges lista los cambios del pedido #number. Solo salen las tareas y los cambios de proyectos que quien mira puede leer
// (conv.WithReadable en ctx; que lea p lo comprueba quien llama): de los demás no queda rastro.
func (s *Service) PedidoChanges(ctx context.Context, p conv.Project, number int) (PedidoChanges, error) {
	var out PedidoChanges
	root, err := s.Get(ctx, p, number)
	if err != nil {
		return out, err
	}
	tree, err := s.Tree(ctx, p, number)
	if err != nil {
		return out, err
	}
	out.Root, out.Tree, out.Truncated = root, tree, tree.More

	refs := map[issueKey]PedidoRef{{p.ID, root.Number}: {ProjectID: p.ID, Number: root.Number}}
	projects := map[uuid.UUID]conv.Project{p.ID: p}
	ids := []uuid.UUID{root.ID}
	for _, n := range tree.Flat() {
		refs[issueKey{n.ProjectID, n.Number}] = PedidoRef{ProjectID: n.ProjectID, Project: n.Project, Number: n.Number}
		if _, had := projects[n.ProjectID]; !had {
			projects[n.ProjectID] = conv.Project{ID: n.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: n.Project}
		}
		ids = append(ids, n.ID)
	}
	links, err := s.q.PedidoLinks(ctx, store.PedidoLinksParams{IssueIds: ids, MaxRows: costMaxRows})
	if err != nil {
		return out, err
	}
	out.Truncated = out.Truncated || len(links) == costMaxRows

	// Los nombres de antes de cada proyecto, para leer la tarea de jig como se escribió.
	texts := map[uuid.UUID][]string{}
	for _, l := range links {
		texts[l.ProjectID] = append(texts[l.ProjectID], l.Task)
	}
	old := map[uuid.UUID]Antes{}
	for id, t := range texts {
		if pr, mine := projects[id]; mine {
			if old[id], err = s.formerNames(ctx, pr, t...); err != nil {
				return out, err
			}
		}
	}

	byLand := map[costChange]*PedidoChange{}
	var order []costChange
	shared := map[costChange]bool{}
	for _, l := range links {
		if !conv.CanRead(ctx, p.ID, l.ProjectID) {
			continue
		}
		k := costChange{l.ProjectID, l.Tx}
		same := l.ProjectID == l.IssueProjectID
		at := issueKey{l.IssueProjectID, int(l.IssueNumber)}
		ref, in := refs[at]
		if !in {
			// De un issue de fuera: basta saber que lo hay, y solo si se puede leer su proyecto.
			shared[k] = shared[k] || landClaims(l.Rel, l.NotClosed) && conv.CanRead(ctx, p.ID, l.IssueProjectID)
			continue
		}
		if !ofIssue(l.Rel, l.NotClosed, l.Task, ref.Number, same, projects[ref.ProjectID], old[ref.ProjectID]) {
			continue
		}
		c := byLand[k]
		if c == nil {
			pr := conv.Project{ID: l.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: l.Slug}
			c = &PedidoChange{Project: pr, JigdProject: l.JigdProject, Tx: uint64(l.Tx), Agent: l.Agent, Human: mensaje.SinCorreos(l.Human),
				Motive: mensaje.Titulo(l.Motive), Task: mensaje.SinCorreos(l.Task), At: l.LandedAt.Time, Declared: l.Declared,
				fixing: map[issueKey]string{}}
			byLand[k] = c
			order = append(order, k)
		}
		if !slices.Contains(c.Issues, ref) {
			c.Issues = append(c.Issues, ref)
		}
		c.Claims = c.Claims || landClaims(l.Rel, l.NotClosed)
		switch {
		case l.NotClosed != "":
			c.fixing[at] = fixRefused
		case l.Rel == "fixes" && l.State == "pending":
			c.fixing[at] = fixPending
		}
	}

	txs := map[uuid.UUID][]int64{}
	for _, k := range order {
		txs[k.project] = append(txs[k.project], k.tx)
	}
	for id, list := range txs {
		states, err := s.revertStates(ctx, conv.Project{ID: id}, list)
		if err != nil {
			return out, err
		}
		var by []int64
		for tx, st := range states {
			if st.by == 0 { // la reversión se revirtió: el cambio vuelve a estar puesto
				continue
			}
			byLand[costChange{id, tx}].RevertedBy = uint64(st.by)
			by = append(by, st.by)
		}
		if len(by) == 0 {
			continue
		}
		// La hora de todas las reversiones, de una vez. Una propuesta «Deshacer» aún sin indexar no tiene.
		records, err := s.q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: id, Txs: by})
		if err != nil {
			return out, err
		}
		for _, r := range records {
			for tx, st := range states {
				if st.by == r.Tx {
					byLand[costChange{id, tx}].RevertedAt = r.LandedAt.Time
				}
			}
		}
	}
	for _, k := range order {
		c := byLand[k]
		c.Shared = shared[k]
		slices.SortFunc(c.Issues, func(a, b PedidoRef) int {
			return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Number, b.Number))
		})
		out.Changes = append(out.Changes, *c)
	}
	return out, nil
}

// issueKey es un issue por su proyecto y número.
type issueKey struct {
	project uuid.UUID
	number  int
}
