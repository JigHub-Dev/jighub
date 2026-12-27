package analysis

// La evolución de cada herramienta: sus informes del tronco, del @N más alto al más bajo, cada uno con lo que cambió respecto
// al anterior. Sale de los informes que se conservan (MaxReports); no se guarda nada aparte.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Trend son los últimos informes de una clase, herramienta y categoría.
type Trend struct {
	Kind, Tool, Category string
	Points               []TrendPoint // el más nuevo primero
}

// TrendPoint es un informe: Value es la cobertura o el número de resultados y Change, lo que se movió desde el anterior (vacío
// en el más antiguo o si no hay con qué comparar). Better dice si fue a mejor (1), a peor (-1) o igual (0).
type TrendPoint struct {
	Tx            uint64
	Value, Change string
	Better        int
}

// Trends arma la evolución de las series con al menos dos informes, hasta max puntos cada una, ordenadas por clase y nombre.
func Trends(all []Report, max int) []Trend {
	series := map[[3]string][]Report{}
	for _, r := range all {
		key := [3]string{r.Kind, r.Tool, r.Category}
		series[key] = append(series[key], r)
	}
	var out []Trend
	for key, list := range series {
		if len(list) < 2 {
			continue
		}
		slices.SortFunc(list, func(a, b Report) int { return cmp.Compare(b.Tx, a.Tx) })
		t := Trend{Kind: key[0], Tool: key[1], Category: key[2]}
		for i, r := range list[:min(len(list), max)] {
			p := TrendPoint{Tx: r.Tx, Value: trendValue(r)}
			if i+1 < len(list) {
				p.Change, p.Better = trendChange(list[i+1], r)
			}
			t.Points = append(t.Points, p)
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Trend) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Tool, b.Tool), cmp.Compare(a.Category, b.Category))
	})
	return out
}

func trendValue(r Report) string {
	switch {
	case r.Kind != KindCoverage:
		return fmt.Sprint(r.Results)
	case r.LinesTotal <= 0:
		return textos.CodigoAnalisisSinLineas.En(idioma.ES)
	}
	return percent(tenths(r.LinesCovered, r.LinesTotal))
}

// trendChange dice cuánto se movió de before a after: puntos de cobertura (más es mejor) o resultados (menos es mejor).
func trendChange(before, after Report) (string, int) {
	if after.Kind == KindCoverage {
		if before.LinesTotal <= 0 || after.LinesTotal <= 0 {
			return "", 0
		}
		d := tenths(after.LinesCovered, after.LinesTotal) - tenths(before.LinesCovered, before.LinesTotal)
		switch {
		case d > 0:
			return fmt.Sprintf("+%d,%d puntos", d/10, d%10), 1 // idioma: no
		case d < 0:
			return fmt.Sprintf("-%d,%d puntos", -d/10, -d%10), -1 // idioma: no
		}
		return textos.CodigoAnalisisIgual.En(idioma.ES), 0
	}
	switch d := after.Results - before.Results; {
	case d > 0:
		return fmt.Sprintf("+%d", d), -1
	case d < 0:
		return fmt.Sprintf("%d", d), 1
	}
	return textos.CodigoAnalisisIgual.En(idioma.ES), 0
}

// ValueText y ChangeText son Value y Change en el idioma de ctx.
func (p TrendPoint) ValueText(ctx context.Context) string { return trendText(ctx, p.Value) }

func (p TrendPoint) ChangeText(ctx context.Context) string { return trendText(ctx, p.Change) }

func trendText(ctx context.Context, s string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return s
	}
	for _, fixed := range []idioma.Texto{textos.CodigoAnalisisSinLineas, textos.CodigoAnalisisIgual} {
		if s == fixed.En(idioma.ES) {
			return fixed.T(ctx)
		}
	}
	if n, ok := strings.CutSuffix(s, " puntos"); ok {
		return textos.CodigoAnalisisPuntos.T(ctx, strings.Replace(n, ",", ".", 1))
	}
	if n, ok := strings.CutSuffix(s, " %"); ok {
		return textos.CodigoAnalisisPorciento.T(ctx, strings.Replace(n, ",", ".", 1))
	}
	return s
}
