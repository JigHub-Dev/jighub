package web

// El dibujo del mapa de dependencias: SVG armado en el servidor, sin guiones, enlaces ni nada de fuera. Lo usado queda a la
// izquierda y quien lo usa a la derecha; cada flecha va de quien usa a lo que usa. Todo texto va escapado.

import (
	"context"
	"fmt"
	"html"
	"strings"
	"unicode"

	"jighub/internal/deps"
	"jighub/internal/textos"
)

const (
	mapBoxW, mapBoxH   = 184, 32
	mapGapX, mapGapY   = 88, 14
	mapPad             = 16
	mapLabel           = 22  // letras de un nombre que caben en su caja
	maxMapDrawnArrows  = 300 // con más, el dibujo no se lee: queda la tabla
	maxMapArrowDetails = 6
)

// svgText deja el texto listo para ir dentro de un elemento: sin caracteres de control y escapado.
func svgText(s string) string {
	return html.EscapeString(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")))
}

// depsMapSVG es depsMapDrawing sin idioma pedido.
func depsMapSVG(m deps.Map) string { return depsMapDrawing(context.Background(), m) }

// depsMapDrawing dibuja las relaciones del mapa; vacío si no hay ninguna o son demasiadas.
func depsMapDrawing(ctx context.Context, m deps.Map) string {
	if len(m.Edges) == 0 || len(m.Edges) > maxMapDrawnArrows {
		return ""
	}
	type box struct {
		x, y, col int
		cycle     bool
	}
	boxes := map[string]*box{}
	for _, e := range m.Edges {
		boxes[e.From], boxes[e.To] = &box{}, &box{}
	}
	rows := map[int]int{}
	cols, high := 0, 0
	var order []string
	for _, step := range deps.Order(m.Edges, nil) {
		for _, name := range step.Projects {
			b := boxes[name]
			if b == nil {
				continue
			}
			b.col, b.cycle = step.Level, step.Cycle
			b.x = mapPad + step.Level*(mapBoxW+mapGapX)
			b.y = mapPad + rows[step.Level]*(mapBoxH+mapGapY)
			rows[step.Level]++
			cols, high = max(cols, step.Level+1), max(high, rows[step.Level])
			order = append(order, name)
		}
	}
	// El margen de la derecha deja sitio a las flechas de un ciclo, que salen y entran por ese lado.
	width := 2*mapPad + cols*mapBoxW + (cols-1)*mapGapX + mapGapX/2
	height := 2*mapPad + high*(mapBoxH+mapGapY) - mapGapY

	var out strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="%s">`,
		width, height, width, height, html.EscapeString(textos.CodigoAnalisisSVGMapa.T(ctx, len(order), len(m.Edges))))
	for _, e := range m.Edges {
		a, b := boxes[e.From], boxes[e.To]
		if a == nil || b == nil {
			continue
		}
		y1, y2 := a.y+mapBoxH/2, b.y+mapBoxH/2
		x1, x2 := a.x, b.x+mapBoxW
		c1, c2 := x1-mapGapX/2, x2+mapGapX/2
		if a.col <= b.col { // dentro de un ciclo
			x1 = a.x + mapBoxW
			c1 = x1 + mapGapX/2
		}
		names := make([]string, 0, maxMapArrowDetails)
		for _, u := range e.Packages[:min(len(e.Packages), maxMapArrowDetails)] {
			names = append(names, u.Name)
		}
		fmt.Fprintf(&out, `<g><title>%s</title><path d="M%d %d C%d %d %d %d %d %d" fill="none" stroke="currentColor" stroke-opacity="0.55" stroke-width="1.5"/>`,
			svgText(textos.CodigoAnalisisSVGUsa.T(ctx, e.From, e.To, strings.Join(names, ", "))), x1, y1, c1, y1, c2, y2, x2+7, y2)
		fmt.Fprintf(&out, `<path d="M%d %d L%d %d L%d %d Z" fill="currentColor" fill-opacity="0.7"/></g>`, x2, y2, x2+8, y2-4, x2+8, y2+4)
	}
	for _, name := range order {
		b := boxes[name]
		label := []rune(name)
		if len(label) > mapLabel {
			label = append(label[:mapLabel-1], '…')
		}
		dash := ""
		if b.cycle {
			dash = ` stroke-dasharray="4 3"`
		}
		fmt.Fprintf(&out, `<g><title>%s</title><rect x="%d" y="%d" width="%d" height="%d" rx="6" fill="none" stroke="currentColor" stroke-opacity="0.7"%s/><text x="%d" y="%d" fill="currentColor" font-size="13">%s</text></g>`,
			svgText(name), b.x, b.y, mapBoxW, mapBoxH, dash, b.x+10, b.y+mapBoxH/2+5, svgText(string(label)))
	}
	out.WriteString(`</svg>`)
	return out.String()
}
