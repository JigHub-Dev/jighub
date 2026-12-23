package porrevisar

// La señal de análisis de la cola: cuántos resultados de SARIF hay en lo que se pide revisar. Solo informa: no cambia el orden
// ni bloquea nada (docs/diseno/COLA-DE-REVISION.md). Los resultados los ve quien puede entrar cambios (project.land): a los
// demás no se les dice ni que los hay.

import (
	"context"
	"log/slog"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/store"
)

type signalKey struct {
	project uuid.UUID
	number  int
	tx      uint64
}

// signals pone la señal en las filas de propuestas y de cambios de los proyectos donde actor puede entrar cambios. Si la
// consulta falla, la cola sale sin señal.
func (s Service) signals(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, q *Queue) {
	may := map[uuid.UUID]bool{}
	var changeProjects, propProjects []uuid.UUID
	var txs []int64
	var numbers []int32
	for _, it := range q.Items {
		if !reviewsCode(it.Kind) {
			continue
		}
		ok, seen := may[it.Project]
		if !seen {
			p, found := byID[it.Project]
			ok = found && s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
			may[it.Project] = ok
		}
		switch {
		case !ok:
		case it.Number > 0:
			propProjects, numbers = appendOnce(propProjects, it.Project), append(numbers, int32(it.Number))
		case it.Tx > 0:
			changeProjects, txs = appendOnce(changeProjects, it.Project), append(txs, int64(it.Tx))
		}
	}
	found := map[signalKey][2]int{}
	if len(numbers) > 0 {
		rows, err := s.Q.CountAnalysisSignalProposals(ctx, store.CountAnalysisSignalProposalsParams{ProjectIds: propProjects, Numbers: numbers})
		if err != nil {
			slog.WarnContext(ctx, "cola de revisión: análisis de propuestas", "error", err)
		}
		for _, r := range rows {
			found[signalKey{project: r.ProjectID, number: int(r.Number)}] = [2]int{int(r.OpenCount), int(r.GraveCount)}
		}
	}
	if len(txs) > 0 {
		rows, err := s.Q.CountAnalysisSignalChanges(ctx, store.CountAnalysisSignalChangesParams{ProjectIds: changeProjects, Txs: txs})
		if err != nil {
			slog.WarnContext(ctx, "cola de revisión: análisis de cambios", "error", err)
		}
		for _, r := range rows {
			found[signalKey{project: r.ProjectID, tx: uint64(r.Tx)}] = [2]int{int(r.OpenCount), int(r.GraveCount)}
		}
	}
	attachSignals(q.Items, may, found)
	s.failedTests(ctx, may, changeProjects, txs, propProjects, numbers, q)
	s.unmet(ctx, may, propProjects, numbers, q)
}

// unmetMax son las propuestas de la cola a las que se les miran los umbrales: cada una cuesta varias consultas.
const unmetMax = 30

// unmet cuenta los umbrales sin cumplir de las propuestas de proyectos que piden alguno. may ya dice dónde se ven.
func (s Service) unmet(ctx context.Context, may map[uuid.UUID]bool, projects []uuid.UUID, numbers []int32, q *Queue) {
	if len(numbers) == 0 {
		return
	}
	rows, err := s.Q.ListAnalysisThresholdProposals(ctx, store.ListAnalysisThresholdProposalsParams{ProjectIds: projects, Numbers: numbers})
	if err != nil {
		slog.WarnContext(ctx, "cola de revisión: umbrales de análisis", "error", err)
		return
	}
	if len(rows) == 0 {
		return
	}
	at := map[signalKey][]int{}
	for i, it := range q.Items {
		if reviewsCode(it.Kind) && may[it.Project] && it.Number > 0 {
			key := signalKey{project: it.Project, number: it.Number}
			at[key] = append(at[key], i)
		}
	}
	checked := 0
	for _, r := range rows {
		items := at[signalKey{project: r.ProjectID, number: int(r.Number)}]
		if len(items) == 0 || checked >= unmetMax {
			continue
		}
		checked++
		results, err := (&analysis.Service{Q: s.Q}).CheckProposal(ctx, r.ProjectID, r.ID, int(r.Rev))
		if err != nil {
			slog.WarnContext(ctx, "cola de revisión: umbrales de análisis", "error", err)
			return
		}
		for _, i := range items {
			q.Items[i].Unmet = analysis.Failing(results)
		}
	}
}

// attachSignals reparte las cuentas: solo a las filas de código de un proyecto donde se pueden ver.
func attachSignals(items []Item, may map[uuid.UUID]bool, found map[signalKey][2]int) {
	for i, it := range items {
		if !reviewsCode(it.Kind) || !may[it.Project] {
			continue
		}
		n := found[signalKey{it.Project, it.Number, it.Tx}]
		items[i].Findings, items[i].Severe = n[0], n[1]
	}
}

// reviewsCode dice si la fila pide mirar código: una propuesta o un cambio.
func reviewsCode(kind string) bool {
	return slices.Contains([]string{KindVeto, KindAsked, KindChange, KindSince, KindFree}, kind)
}

func appendOnce(list []uuid.UUID, id uuid.UUID) []uuid.UUID {
	if slices.Contains(list, id) {
		return list
	}
	return append(list, id)
}

// Signal es la señal en palabras: las pruebas que fallan y el análisis; vacía sin nada. En un cambio son los resultados
// nuevos; en una propuesta, los de sus archivos.
func (it Item) Signal() string {
	tests, rest := it.testSignal(), it.analysisSignal()
	if tests == "" || rest == "" {
		return tests + rest
	}
	return tests + "; " + rest
}

func (it Item) analysisSignal() string {
	unmet := ""
	if it.Unmet == 1 {
		unmet = "no cumple 1 umbral de análisis"
	} else if it.Unmet > 1 {
		unmet = "no cumple " + strconv.Itoa(it.Unmet) + " umbrales de análisis"
	}
	if it.Findings == 0 {
		return unmet
	}
	out := "análisis: " + strconv.Itoa(it.Findings) + " resultado"
	if it.Findings > 1 {
		out += "s"
	}
	if it.Tx > 0 {
		out += " nuevo"
		if it.Findings > 1 {
			out += "s"
		}
	}
	if it.Severe > 0 {
		out += " (" + strconv.Itoa(it.Severe) + " grave"
		if it.Severe > 1 {
			out += "s"
		}
		out += ")"
	}
	if unmet != "" {
		out += "; " + unmet
	}
	return out
}
