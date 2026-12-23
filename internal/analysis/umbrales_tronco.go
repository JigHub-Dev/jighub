package analysis

// Los umbrales marcados para el principal (Threshold.Trunk) se suman a los checks de cada @N: los de resultados a
// jighub/analisis y los de cobertura a jighub/cobertura. Así los ve quien ya veía esos checks y nadie más. En un @N, «nuevo»
// es lo mismo que para el umbral de gravedad (frente al último @N verde, salvo gate_all), y la cobertura es la total de los
// informes de ese formato: del tronco no se guardan las líneas cambiadas.

import (
	"strings"

	"jighub/internal/checks"
)

// onTrunk dice si el umbral mira ese informe en los @N del principal.
func (t Threshold) onTrunk(r Report) bool {
	kind := KindSARIF
	if t.Kind == ThresholdCoverage {
		kind = KindCoverage
	}
	return t.Trunk && r.Kind == kind && (t.Tool == "" || strings.EqualFold(r.Tool, t.Tool))
}

// trunkReports son los informes de tx que mira el umbral: cuántos, si alguno dejó resultados fuera y sus líneas.
func trunkReports(t Threshold, all []Report, tx uint64) (n int, partial bool, covered, total int64) {
	for _, r := range all {
		if r.Tx == tx && t.onTrunk(r) {
			n++
			partial = partial || r.Omitted > 0
			covered += r.LinesCovered
			total += r.LinesTotal
		}
	}
	return n, partial, covered, total
}

// worse da el peor de dos veredictos de cobertura: fallo, después error, después bien. Sin el primero, el segundo.
func worse(a, b verdict) verdict {
	rank := map[string]int{checks.Failure: 2, checks.Error: 1}
	if a.name == "" || rank[b.state] > rank[a.state] {
		return b
	}
	return a
}
