package md

// Un bloque ```geojson, ```topojson o ```stl sale dibujado, como el archivo en Código: SVG propio con solo números en los
// trazos y los nombres escapados. El texto queda debajo, en un desplegable.

import (
	"html"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"

	"jighub/internal/geojson"
	"jighub/internal/stl"
)

const (
	maxPlanSource = 64 << 10
	maxPlans      = 4         // por documento
	maxPlanHTML   = 256 << 10 // cada dibujo
)

const (
	attrPlans    = "jh-planos"
	attrPlanDone = "jh-plano-hecho"
)

// planSVG es el dibujo de body; "" si no se puede leer o sale demasiado grande.
func planSVG(lang string, body []byte) (svg, label string) {
	var b strings.Builder
	open := func(viewBox string) {
		b.WriteString(`<svg viewBox="` + viewBox + `" role="img" aria-label="` + label + `">`)
	}
	path := func(class, d string) {
		if d != "" && b.Len() <= maxPlanHTML {
			b.WriteString(`<path class="` + class + `" d="` + d + `"></path>`)
		}
	}
	switch lang {
	case "geojson", "topojson":
		m, err := geojson.Parse(body)
		if err != nil || len(m.Elements) == 0 {
			return "", ""
		}
		label = "Mapa (" + lang + ")"
		open(m.ViewBox)
		for _, e := range m.Elements {
			if b.Len() > maxPlanHTML {
				break
			}
			b.WriteString("<g>")
			if e.Name != "" {
				b.WriteString("<title>" + string(util.EscapeHTML([]byte(e.Name))) + "</title>")
			}
			path("geo-area", e.Areas)
			path("geo-linea", e.Lines)
			path("geo-punto", e.Points)
			b.WriteString("</g>")
		}
	case "stl":
		m, err := stl.Parse(body)
		if err != nil {
			return "", ""
		}
		label = "Pieza 3D (stl)"
		d := m.Draw(stl.Views[0])
		open(d.ViewBox)
		for _, p := range d.Paths {
			path("pieza-t"+strconv.Itoa(p.Shade), p.D)
		}
	default:
		return "", ""
	}
	if b.Len() > maxPlanHTML {
		return "", ""
	}
	b.WriteString("</svg>")
	return b.String(), label
}

// Figure es solo el dibujo de un bloque ```geojson, ```topojson o ```stl escrito con sus vallas; "" si no lo es o no se puede
// dibujar. Lo usa la comparación de mapas y piezas.
func Figure(lang, block string) string {
	body, ok := strings.CutPrefix(block, "```"+lang+"\n")
	if !ok {
		return ""
	}
	if body = strings.TrimSuffix(body, "\n```"); len(body) > maxPlanSource {
		return ""
	}
	if lang == "mermaid" { // como el bloque de un README: sale el texto y la web lo cambia por el dibujo en su marco aislado
		return `<figure class="diagrama"><figcaption class="diagrama-etiqueta">Diagrama (mermaid)</figcaption><pre><code class="language-mermaid">` +
			html.EscapeString(body) + "</code></pre></figure>"
	}
	svg, _ := planSVG(lang, []byte(body))
	if svg == "" {
		return ""
	}
	return `<figure class="md-plano">` + svg + `</figure>`
}

// writePlan pinta el bloque como dibujo; false si no toca y quien llama lo muestra como código.
func writePlan(w util.BufWriter, n ast.Node, lang string, body []byte) bool {
	if lang != "geojson" && lang != "topojson" && lang != "stl" || len(body) > maxPlanSource {
		return false
	}
	doc := n.OwnerDocument()
	used := 0
	if v, ok := doc.AttributeString(attrPlans); ok {
		used, _ = v.(int)
	}
	if used >= maxPlans {
		return false
	}
	doc.SetAttributeString(attrPlans, used+1) // los que fallan también cuentan: leerlos cuesta igual
	svg, label := planSVG(lang, body)
	if svg == "" {
		return false
	}
	grow(w, len(svg)+2*len(body))
	_, _ = w.WriteString(`<figure class="md-plano">` + svg + `<details><summary>` + label + `: ver el texto</summary><pre tabindex="0"><code class="language-` + lang + `">`)
	_, _ = w.Write(util.EscapeHTML(body))
	_, _ = w.WriteString("</code></pre></details></figure>\n")
	return true
}
