package deployments

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Qué sale en una subida: lo que cambia en un sitio al pasar del @A al @B (docs/diseno/despliegues.md). Con un tronco lineal
// son los cambios (A, B], descontando lo que un `jig revert` ya deshizo, más lo que B retira o devuelve de lo que A tenía.

// maxShipList es el tope de cambios que se retiran o vuelven que se nombran.
const maxShipList = 200

// FixedIssue es un issue que alguno de los cambios que salen dice corregir.
type FixedIssue struct {
	Number int
	Title  string
	Tx     uint64 // el cambio más nuevo del rango que lo corrige
	Closed bool   // falso: aún no se cerró (el cierre espera a que el cambio pase la verificación)
}

// Shipment es lo que sale entre dos @N.
type Shipment struct {
	From, To uint64
	Summary  releases.Summary // solo lo que de verdad sale
	Dropped  []Change         // del rango, pero ya revertidos en To
	Removed  []Change         // estaban en From y To los deshace
	Restored []Change         // estaban deshechos en From y To los devuelve
	Issues   []FixedIssue
}

// Empty dice que en To no hay nada distinto que contar.
func (sh Shipment) Empty() bool {
	return sh.Summary.Total == 0 && len(sh.Removed) == 0 && len(sh.Restored) == 0
}

// Before es el @N correcto que había en el entorno de d antes de él; 0 si fue el primero.
func (s *Service) Before(ctx context.Context, p store.Project, d Deployment) (uint64, error) {
	// Sin terminar no hay «antes»: lo que traería es desde lo que el entorno tiene ahora.
	if d.FinishedAt.IsZero() {
		current, err := s.current(ctx, p)
		if err != nil {
			return 0, err
		}
		return uint64(current[d.envID].Tx), nil
	}
	tx, err := s.q.DeploymentBefore(ctx, store.DeploymentBeforeParams{ProjectID: p.ID, EnvironmentID: d.envID, ID: d.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return uint64(tx), err
}

// EnvironmentID es el entorno del despliegue (dos entornos pueden haber tenido el mismo nombre).
func (d Deployment) EnvironmentID() uuid.UUID { return d.envID }

// Shipment reparte el resumen de (FromTx, ToTx] entre lo que sale y lo que no, y le añade los issues.
func (s *Service) Shipment(ctx context.Context, p store.Project, sum releases.Summary) (Shipment, error) {
	from, to := sum.FromTx, sum.ToTx
	sh := Shipment{From: from, To: to, Summary: sum}
	if to <= from {
		return sh, nil
	}
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: 1})
	if err != nil {
		return sh, err
	}
	gone, before := undone(reverts, to), undone(reverts, from)

	dropped := map[uint64]bool{}
	labels := map[string]int{}
	agents, people := map[string]int{}, map[string]int{}
	var tasks []releases.TaskGroup
	for _, g := range sum.Tasks {
		kept := releases.TaskGroup{Task: g.Task}
		for _, it := range g.Items {
			if by := gone[it.Tx]; by != 0 {
				dropped[it.Tx] = true
				if len(sh.Dropped) < maxShipList {
					sh.Dropped = append(sh.Dropped, Change{Tx: it.Tx, Motive: it.Motive, Agent: it.Agent, RevertedBy: by})
				}
				continue
			}
			it.Reverted = false // lo revertido después de To sigue saliendo
			kept.Items = append(kept.Items, it)
			agents[it.Agent]++
			if it.Human != "" {
				people[it.Human]++
			}
			for _, l := range it.Labels {
				labels[l]++
			}
		}
		if len(kept.Items) > 0 {
			tasks = append(tasks, kept)
		}
	}
	sh.Summary.Tasks = tasks
	sh.Summary.Total = max(sum.Total-len(dropped), 0)
	// Lo deshecho dentro del rango ya viene aparte y sin contar: se nombra con lo que no sale.
	for _, it := range sum.Undone {
		dropped[it.Tx] = true
		if len(sh.Dropped) < maxShipList {
			sh.Dropped = append(sh.Dropped, Change{Tx: it.Tx, Motive: it.Motive, Agent: it.Agent, RevertedBy: it.UndoneBy})
		}
	}
	sh.Summary.Undone = nil
	sh.Summary.Reverted = 0
	sh.Summary.Labels = nil
	for _, l := range sum.Labels {
		if n := labels[l.Name]; n > 0 {
			sh.Summary.Labels = append(sh.Summary.Labels, releases.LabelCount{Name: l.Name, Color: l.Color, Count: n})
		}
	}
	sh.Summary.Agents, sh.Summary.People = contributorsOf(agents), contributorsOf(people)

	// Lo de antes de From que cambia de estado: se pide el motivo de cada uno.
	var removed, restored []uint64
	for of := range gone {
		if of <= from && before[of] == 0 {
			removed = append(removed, of)
		}
	}
	for of := range before {
		if of <= from && gone[of] == 0 {
			restored = append(restored, of)
		}
	}
	if sh.Removed, err = s.shipChanges(ctx, p, removed, gone); err != nil {
		return sh, err
	}
	if sh.Restored, err = s.shipChanges(ctx, p, restored, nil); err != nil {
		return sh, err
	}

	rows, err := s.q.ListIssuesOfLands(ctx, store.ListIssuesOfLandsParams{ProjectID: p.ID, AfterTx: int64(from), ToTx: int64(to)})
	if err != nil {
		return sh, err
	}
	at := map[int]int{}
	for _, r := range rows {
		if gone[uint64(r.Tx)] != 0 {
			continue
		}
		issue := FixedIssue{Number: int(r.Number), Title: r.Title, Tx: uint64(r.Tx), Closed: r.State == "closed"}
		if i, seen := at[issue.Number]; seen {
			sh.Issues[i] = issue
			continue
		}
		at[issue.Number] = len(sh.Issues)
		sh.Issues = append(sh.Issues, issue)
	}
	return sh, nil
}

// shipChanges son esos @N, del más viejo al más nuevo, sin las reversiones (lo que se cuenta es el cambio que deshacen o devuelven).
func (s *Service) shipChanges(ctx context.Context, p store.Project, txs []uint64, by map[uint64]uint64) ([]Change, error) {
	if len(txs) == 0 {
		return nil, nil
	}
	slices.Sort(txs)
	if len(txs) > maxShipList {
		txs = txs[len(txs)-maxShipList:]
	}
	ids := make([]int64, len(txs))
	for i, tx := range txs {
		ids[i] = int64(tx)
	}
	rows, err := s.q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: ids})
	if err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Tx < rows[j].Tx })
	var out []Change
	for _, r := range rows {
		if r.Kind == "revert" {
			continue
		}
		out = append(out, Change{Tx: uint64(r.Tx), Motive: r.Motive, Agent: r.Agent, RevertedBy: by[uint64(r.Tx)]})
	}
	s.sign(ctx, p, out)
	return out, nil
}

func contributorsOf(m map[string]int) []releases.Contributor {
	out := make([]releases.Contributor, 0, len(m))
	for n, c := range m {
		out = append(out, releases.Contributor{Name: n, Changes: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Changes != out[j].Changes {
			return out[i].Changes > out[j].Changes
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Text es la subida en Markdown, para pegar en un aviso o en un issue.
func (sh Shipment) Text(title string) string { return sh.TextIn(textos.EntregaAES(), title) }

// TextIn es Text en el idioma de ctx.
func (sh Shipment) TextIn(ctx context.Context, title string) string {
	var b strings.Builder
	at := func(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	b.WriteString("## " + title + "\n\n")
	if sh.From == 0 {
		b.WriteString(textos.EntregaFPrimeraSubida.T(ctx, at(sh.To)))
	} else {
		b.WriteString(textos.EntregaFDeA.T(ctx, at(sh.From), at(sh.To)))
	}
	b.WriteString(": " + textos.EntregaFNCambios.T(ctx, sh.Summary.Total) + ".\n")
	if len(sh.Issues) > 0 {
		b.WriteString("\n### Issues\n\n")
		for _, i := range sh.Issues {
			b.WriteString("- #" + strconv.Itoa(i.Number) + " " + line(i.Title) + " (" + at(i.Tx) + ")\n")
		}
	}
	listed := 0
	for _, g := range sh.Summary.Tasks {
		name := line(g.Task)
		if name == "" {
			name = textos.EntregaFSinTarea.T(ctx)
		}
		b.WriteString("\n### " + name + "\n\n")
		for _, it := range g.Items {
			b.WriteString("- " + at(it.Tx) + " " + line(it.Motive) + "\n")
			listed++
		}
	}
	if rest := sh.Summary.Total - listed; sh.Summary.Truncated && rest > 0 {
		b.WriteString("\n" + textos.EntregaFYMas.T(ctx, rest) + "\n")
	}
	if len(sh.Removed) > 0 {
		b.WriteString("\n### " + textos.EntregaFSeRetira.T(ctx) + "\n\n")
		for _, c := range sh.Removed {
			b.WriteString("- " + at(c.Tx) + " " + line(c.Motive) + " (" + textos.EntregaFRevertidoEn.T(ctx, at(c.RevertedBy)) + ")\n")
		}
	}
	if len(sh.Restored) > 0 {
		b.WriteString("\n### " + textos.EntregaFVuelve.T(ctx) + "\n\n")
		for _, c := range sh.Restored {
			b.WriteString("- " + at(c.Tx) + " " + line(c.Motive) + "\n")
		}
	}
	return b.String()
}

// At dice, por @N, qué entornos tienen puesto exactamente ese cambio.
func (s *Service) At(ctx context.Context, p store.Project) (map[uint64][]string, error) {
	rows, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return nil, err
	}
	out := map[uint64][]string{}
	for _, env := range rows {
		if d, ok := current[env.ID]; ok {
			out[uint64(d.Tx)] = append(out[uint64(d.Tx)], env.Name)
		}
	}
	return out, nil
}

// Undone dice si el cambio tx está deshecho contando solo las reversiones hasta el @N upTo (RevertsFrom, la más nueva primero).
func Undone(reverts []store.RevertsFromRow, tx, upTo uint64) bool {
	return undone(reverts, upTo)[tx] != 0
}
