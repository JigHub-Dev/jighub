package analysis

// Los umbrales por herramienta que se miran en una versión de propuesta: sin resultados nuevos de un nivel, o un mínimo de
// cobertura de las líneas cambiadas. De fábrica no hay ninguno; uno puesto solo avisa, y bloquea la unión cuando una persona
// que mantiene el proyecto lo marca así (internal/proposals). Se calculan con lo enviado sobre la versión (proposal.go), sin
// lo descartado. Ningún texto del informe sale de aquí: solo cuentas.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Clases de umbral.
const (
	ThresholdFindings = "findings"
	ThresholdCoverage = "coverage"
)

// MaxThresholds son los umbrales que caben en un proyecto.
const MaxThresholds = 20

// Cómo queda un umbral en una versión.
const (
	ThresholdPass    = "pass"
	ThresholdFail    = "fail"
	ThresholdPending = "pending" // falta el informe: en uno que bloquea, tampoco se une
)

var (
	ErrThreshold = errors.New("un umbral es de «findings» con nivel error, warning o note, o de «coverage» con un mínimo de 1 a 100")
	// ErrThresholdLimit es pasar de los que caben.
	ErrThresholdLimit = fmt.Errorf("un proyecto tiene como mucho %d umbrales: quita alguno", MaxThresholds)
)

// Threshold es un umbral del proyecto. Hay uno por clase y herramienta.
type Threshold struct {
	Kind   string // ThresholdFindings o ThresholdCoverage
	Tool   string // la herramienta, o el formato de cobertura; vacío, cualquiera
	Level  string // con findings: error, warning o note (ese o peor)
	Min    int    // con coverage: porcentaje de las líneas cambiadas
	Blocks bool   // sin cumplirlo no se une la propuesta
	Trunk  bool   // se mira además en cada @N del principal (gate.go); la cobertura, ahí, es la total de ese @N
}

// ThresholdResult es un umbral mirado en una versión.
type ThresholdResult struct {
	Threshold
	State  string // ThresholdPass, ThresholdFail o ThresholdPending
	Detail string
}

// findingRank es el puesto (0, lo más grave) hasta el que cuenta cada nivel: el mismo que da el nivel a un resultado sin
// gravedad de seguridad (sarif.go).
var findingRank = map[string]int16{"error": 1, "warning": 2, "note": 3}

var levelWords = map[string]string{"error": "error", "warning": "aviso", "note": "nota"}

// Name es el umbral en palabras.
func (t Threshold) Name() string {
	out := "Cobertura de lo cambiado de al menos " + fmt.Sprint(t.Min) + " %"
	if t.Kind == ThresholdFindings {
		out = "Sin resultados nuevos de nivel " + levelWords[t.Level]
		if t.Level != "error" {
			out += " o peor"
		}
	}
	if t.Tool != "" {
		out += " («" + t.Tool + "»)"
	}
	return out
}

// Clean deja el umbral como se guarda, o ErrThreshold.
func (t Threshold) Clean() (Threshold, error) {
	t.Tool = strings.TrimSpace(line(t.Tool, MaxName))
	switch t.Kind {
	case ThresholdFindings:
		if t.Level == "" {
			t.Level = "error"
		}
		if _, ok := findingRank[t.Level]; ok && t.Min == 0 {
			return t, nil
		}
	case ThresholdCoverage:
		if t.Level == "" && t.Min >= 1 && t.Min <= 100 {
			return t, nil
		}
	}
	return t, ErrThreshold
}

// Thresholds son los umbrales del proyecto.
func (s *Service) Thresholds(ctx context.Context, project uuid.UUID) ([]Threshold, error) {
	return thresholdsOf(ctx, s.Q, project)
}

func thresholdsOf(ctx context.Context, q store.Querier, project uuid.UUID) ([]Threshold, error) {
	rows, err := q.ListAnalysisThresholds(ctx, project)
	if err != nil {
		return nil, err
	}
	out := make([]Threshold, len(rows))
	for i, r := range rows {
		out[i] = Threshold{Kind: r.Kind, Tool: r.Tool, Level: r.Level, Min: int(r.MinCoverage), Blocks: r.Blocks, Trunk: r.Trunk}
	}
	return out, nil
}

// thresholdRefusal es por qué un agente no puede dejar next donde había old (found): lo que bloquea lo decide una persona, y un
// agente no relaja nada. "" si puede.
func thresholdRefusal(old Threshold, found bool, next Threshold) string {
	switch {
	case next.Blocks || found && old.Blocks:
		return "Un umbral que bloquea la unión lo pone, cambia o quita una persona que mantenga el proyecto. No se cambió nada."
	case found && (next.Min < old.Min || findingRank[next.Level] < findingRank[old.Level] || old.Trunk && !next.Trunk):
		return "Un agente puede endurecer un umbral, nunca relajarlo: eso lo hace una persona que mantenga el proyecto. No se cambió nada."
	}
	return ""
}

func sameSlot(a, b Threshold) bool { return a.Kind == b.Kind && a.Tool == b.Tool }

func thresholdDetail(t Threshold) map[string]any {
	return map[string]any{"umbral": t.Kind, "herramienta": t.Tool, "nivel": t.Level, "minimo": t.Min, "bloquea": t.Blocks, "en_el_principal": t.Trunk}
}

// SaveThreshold pone o cambia el umbral de esa clase y herramienta. Quien llama comprueba que by mantiene el proyecto.
func (s *Service) SaveThreshold(ctx context.Context, p store.Project, in Threshold, by authz.Actor, ip string) (Threshold, error) {
	t, err := in.Clean()
	if err != nil {
		return t, err
	}
	return t, s.triaged(ctx, p, by, s.change(ctx, p, by, ip, audit.AnalysisSettings, thresholdDetail(t), func(q *store.Queries, _ map[string]any) error {
		list, err := thresholdsOf(ctx, q, p.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(o Threshold) bool { return sameSlot(o, t) })
		var old Threshold
		if i >= 0 {
			old = list[i]
		}
		if by.Kind == "agent" {
			if why := thresholdRefusal(old, i >= 0, t); why != "" {
				return &AgentError{Msg: why}
			}
		}
		if i < 0 && len(list) >= MaxThresholds {
			return ErrThresholdLimit
		}
		return q.UpsertAnalysisThreshold(ctx, store.UpsertAnalysisThresholdParams{ProjectID: p.ID, Kind: t.Kind, Tool: t.Tool,
			Level: t.Level, MinCoverage: int16(t.Min), Blocks: t.Blocks, Trunk: t.Trunk})
	}))
}

// RemoveThreshold quita el umbral de esa clase y herramienta. Es relajar: un agente no.
func (s *Service) RemoveThreshold(ctx context.Context, p store.Project, kind, tool string, by authz.Actor, ip string) error {
	if by.Kind == "agent" {
		return &AgentError{Msg: "Quitar un umbral es relajar lo que el proyecto pide: lo hace una persona que lo mantenga. No se cambió nada."}
	}
	detail := map[string]any{"umbral": kind, "herramienta": tool, "quitado": true}
	return s.triaged(ctx, p, by, s.change(ctx, p, by, ip, audit.AnalysisSettings, detail, func(q *store.Queries, _ map[string]any) error {
		n, err := q.DeleteAnalysisThreshold(ctx, store.DeleteAnalysisThresholdParams{ProjectID: p.ID, Kind: kind, Tool: tool})
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	}))
}

// CheckProposal mira los umbrales del proyecto en la versión rev de la propuesta. Sin umbrales, nil y una sola consulta. No
// autoriza: el detalle solo se enseña a quien ve los resultados.
func (s *Service) CheckProposal(ctx context.Context, project, proposal uuid.UUID, rev int) ([]ThresholdResult, error) {
	list, err := s.Thresholds(ctx, project)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	reports, err := s.ProposalReports(ctx, project, proposal, rev)
	if err != nil {
		return nil, err
	}
	baselines := map[[2]string]map[string]bool{}
	baseline := func(tool, category string) (map[string]bool, error) {
		key := [2]string{tool, category}
		if known, ok := baselines[key]; ok {
			return known, nil
		}
		prints, err := s.Q.ListAnalysisBaselineFingerprints(ctx, store.ListAnalysisBaselineFingerprintsParams{ProjectID: project,
			Tool: tool, Category: category})
		if err != nil {
			return nil, err
		}
		known := make(map[string]bool, len(prints))
		for _, f := range prints {
			known[f] = true
		}
		baselines[key] = known
		return known, nil
	}
	out := make([]ThresholdResult, 0, len(list))
	for _, t := range list {
		kind := KindSARIF
		if t.Kind == ThresholdCoverage {
			kind = KindCoverage
		}
		var mine []ProposalReport
		for _, r := range reports {
			if r.Kind == kind && (t.Tool == "" || strings.EqualFold(r.Tool, t.Tool)) {
				mine = append(mine, r)
			}
		}
		if len(mine) == 0 {
			out = append(out, ThresholdResult{t, ThresholdPending, fmt.Sprintf("La versión %d no tiene ese informe: hay que enviarlo.", rev)})
			continue
		}
		if t.Kind == ThresholdCoverage {
			out = append(out, judgeChanged(t, mine))
			continue
		}
		count, full := 0, false
		for _, r := range mine {
			known, err := baseline(r.Tool, r.Category)
			if err != nil {
				return nil, err
			}
			n, cut := newAtLevel(r, known, findingRank[t.Level])
			count, full = count+n, full || cut
		}
		out = append(out, judgeNew(t, count, full))
	}
	return out, nil
}

// newAtLevel cuenta los resultados de r de puesto maxRank o peor que no están en known. cut: el informe llegó al tope de la
// propuesta y puede haber dejado fuera alguno que contaba.
func newAtLevel(r ProposalReport, known map[string]bool, maxRank int16) (n int, cut bool) {
	for _, f := range r.Findings {
		if f.Rank <= maxRank && !known[f.Fingerprint] {
			n++
		}
	}
	// Van ordenados, lo más grave primero: con el último todavía dentro del nivel, lo cortado también podía estarlo.
	cut = r.Results >= MaxProposalFindings && (len(r.Findings) == 0 || r.Findings[len(r.Findings)-1].Rank <= maxRank)
	return n, cut
}

func judgeNew(t Threshold, count int, full bool) ThresholdResult {
	word := levelWords[t.Level]
	switch {
	case count == 1:
		return ThresholdResult{t, ThresholdFail, "Hay 1 resultado nuevo de nivel " + word + " o peor."}
	case count > 1:
		return ThresholdResult{t, ThresholdFail, fmt.Sprintf("Hay %d resultados nuevos de nivel %s o peor.", count, word)}
	case full:
		return ThresholdResult{t, ThresholdPending, "El informe no cupo entero: no se puede dar por bueno."}
	}
	return ThresholdResult{t, ThresholdPass, "Ninguno nuevo."}
}

// judgeChanged suma lo cubierto de las líneas cambiadas entre varios informes: una línea que cubre alguno está cubierta.
func judgeChanged(t Threshold, reports []ProposalReport) ThresholdResult {
	covered, total, measured := changedCoverage(reports)
	if !measured {
		return ThresholdResult{t, ThresholdPending, "La cobertura se envió sin las líneas cambiadas: hay que enviarla otra vez."}
	}
	if total == 0 {
		return ThresholdResult{t, ThresholdPass, "El informe no mide ninguna de las líneas cambiadas."}
	}
	detail := fmt.Sprintf("Cubiertas %d de %d líneas cambiadas (%d %%); se pide %d %%.", covered, total, covered*100/total, t.Min)
	if covered*100 < int64(t.Min)*total {
		return ThresholdResult{t, ThresholdFail, detail}
	}
	return ThresholdResult{t, ThresholdPass, detail}
}

// changedCoverage cuenta, de las líneas cambiadas que miden los informes, las cubiertas. measured es falso si alguno se envió
// sin las líneas cambiadas.
func changedCoverage(reports []ProposalReport) (covered, total int64, measured bool) {
	added := map[string][]int32{}
	hit, miss := map[string][]int32{}, map[string][]int32{}
	for _, r := range reports {
		if !r.Measured {
			return 0, 0, false
		}
		for path, ranges := range r.Added {
			added[path] = ranges
		}
		for _, f := range r.Files {
			hit[f.Path] = append(hit[f.Path], f.Hit...)
			miss[f.Path] = append(miss[f.Path], f.Miss...)
		}
	}
	for path, ranges := range added {
		changed := mergeRanges(ranges)
		covered += overlap(changed, mergeRanges(hit[path]))
		total += overlap(changed, mergeRanges(append(slices.Clone(hit[path]), miss[path]...)))
	}
	return covered, total, true
}

// mergeRanges ordena y funde pares [desde, hasta, ...] en tramos que no se pisan.
func mergeRanges(pairs []int32) [][2]int32 {
	in := make([][2]int32, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] <= pairs[i+1] {
			in = append(in, [2]int32{pairs[i], pairs[i+1]})
		}
	}
	slices.SortFunc(in, func(a, b [2]int32) int { return int(a[0]) - int(b[0]) })
	out := in[:0]
	for _, r := range in {
		if n := len(out); n > 0 && r[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], r[1])
			continue
		}
		out = append(out, r)
	}
	return out
}

// overlap son las líneas que están en a y en b, los dos ya fundidos.
func overlap(a, b [][2]int32) int64 {
	var n int64
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if from, to := max(a[i][0], b[j][0]), min(a[i][1], b[j][1]); from <= to {
			n += int64(to-from) + 1
		}
		if a[i][1] < b[j][1] {
			i++
		} else {
			j++
		}
	}
	return n
}

// Holds es por qué un umbral que bloquea no deja unir; "" si todos los que bloquean se cumplen.
func Holds(results []ThresholdResult) string {
	for _, r := range results {
		if r.Blocks && r.State != ThresholdPass {
			return "No se cumple «" + r.Name() + "»: " + r.Detail
		}
	}
	return ""
}

// Failing cuenta los umbrales que la versión no cumple, bloqueen o no (sin los que esperan su informe).
func Failing(results []ThresholdResult) int {
	n := 0
	for _, r := range results {
		if r.State == ThresholdFail {
			n++
		}
	}
	return n
}
