package diseno

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Quien no quiere escribir código elige un tema, qué bloques salen y dónde. De ahí salen un HTML y un CSS que pasan por el
// mismo camino que los escritos a mano. Todo son valores de una lista o colores comprobados: nada de lo elegido llega como CSS.

// Theme es el aspecto de todo el perfil. Fondo vacío sigue el claro u oscuro de quien mira.
type Theme struct {
	Background string `json:"fondo"`
	Accent     string `json:"acento"`
	Font       string `json:"fuente"`
	Corners    string `json:"esquinas"`
	Borders    string `json:"bordes"`
	Density    string `json:"densidad"`
}

// Block es un bloque colocado: en qué columna, con qué aspecto y en qué orden (el de la lista).
type Block struct {
	ID      string `json:"id"`
	Narrow  bool   `json:"estrecha"`
	Variant string `json:"variante,omitempty"`
	Boxed   bool   `json:"caja,omitempty"`
}

// Las opciones de cada cosa; la primera es la normal.
var (
	Fonts    = []string{"geist", "bricolage", "mono", "serif"}
	Corners  = []string{"suaves", "rectas", "redondas"}
	Borders  = []string{"finos", "ninguno", "marcados"}
	Density  = []string{"normal", "compacta", "amplia"}
	Variants = map[string][]string{
		"fijados":    {"tarjetas", "lista", "destacado"},
		"proyectos":  {"tarjetas", "lista", "destacado"},
		"calendario": {"completo", "compacto"},
		"actividad":  {"detallada", "resumida"},
		"foto":       {"redonda", "cuadrada", "pequena"},
	}
)

func one(v string, list []string) string {
	if slices.Contains(list, v) {
		return v
	}
	return list[0]
}

// color devuelve #rrggbb en minúsculas, o "" si no lo es.
func color(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if len(v) != 7 || v[0] != '#' {
		return ""
	}
	if _, err := strconv.ParseUint(v[1:], 16, 32); err != nil {
		return ""
	}
	return v
}

// Valid deja el tema y los bloques solo con valores conocidos; un bloque desconocido o repetido se ignora.
func Valid(t Theme, blocks []Block) (Theme, []Block) { return ValidFor(t, blocks, Blocks) }

// ValidFor es Valid con la lista de bloques que admite el diseño (la de un perfil o la de una organización).
func ValidFor(t Theme, blocks []Block, allowed []string) (Theme, []Block) {
	t = Theme{Background: color(t.Background), Accent: color(t.Accent), Font: one(t.Font, Fonts), Corners: one(t.Corners, Corners), Borders: one(t.Borders, Borders), Density: one(t.Density, Density)}
	var out []Block
	seen := map[string]bool{}
	for _, b := range blocks {
		if !slices.Contains(allowed, b.ID) || seen[b.ID] {
			continue
		}
		seen[b.ID] = true
		if vs := Variants[b.ID]; vs != nil {
			b.Variant = one(b.Variant, vs)
		} else {
			b.Variant = ""
		}
		out = append(out, b)
	}
	return t, out
}

// DefaultBlocks es la colocación de partida: como el diseño normal.
func DefaultBlocks() []Block {
	return []Block{
		{ID: "foto", Narrow: true}, {ID: "datos", Narrow: true}, {ID: "seguidores", Narrow: true}, {ID: "insignias", Narrow: true},
		{ID: "organizaciones", Narrow: true}, {ID: "agentes", Narrow: true},
		{ID: "readme"}, {ID: "fijados"}, {ID: "calendario"}, {ID: "actividad"},
	}
}

// luminance es la luminancia relativa de WCAG.
func luminance(c string) float64 {
	n, _ := strconv.ParseUint(c[1:], 16, 32)
	lin := func(v uint64) float64 {
		x := float64(v&255) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(n>>16) + 0.7152*lin(n>>8) + 0.0722*lin(n)
}

func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func mix(a, b string, k float64) string {
	x, _ := strconv.ParseUint(a[1:], 16, 32)
	y, _ := strconv.ParseUint(b[1:], 16, 32)
	var out uint64
	for _, s := range []int{16, 8, 0} {
		v := float64(x>>s&255)*(1-k) + float64(y>>s&255)*k
		out |= uint64(math.Round(v)) << s
	}
	return fmt.Sprintf("#%06x", out)
}

// readable acerca el color al del texto hasta que se lea sobre el fondo (4.5:1).
func readable(c, bg, ink string) string {
	for k := 0.0; k <= 1; k += 0.05 {
		if m := mix(c, ink, k); contrast(m, bg) >= 4.5 {
			return m
		}
	}
	return ink
}

// palette son las variables de color sobre un fondo.
func palette(bg, accent string) string {
	c := colors(bg, accent)
	return fmt.Sprintf("--jh-fondo:%s;--jh-texto:%s;--jh-texto-2:%s;--jh-linea:%s;--jh-panel:%s;--jh-acento:%s;",
		c.bg, c.ink, c.ink2, c.line, c.panel, c.accent)
}

type scheme struct{ bg, ink, ink2, line, panel, accent string }

// colors completa los colores de un tema a partir del fondo y el acento, con el texto legible sobre el fondo.
func colors(bg, accent string) scheme {
	ink := "#101318"
	if contrast("#f5f6f8", bg) > contrast(ink, bg) {
		ink = "#f5f6f8"
	}
	panel := mix(bg, ink, 0.04) // el texto se ajusta contra el panel, que es el fondo donde menos contrasta
	return scheme{bg, ink, readable(mix(ink, bg, 0.3), panel, ink), mix(bg, ink, 0.16), panel, readable(accent, panel, ink)}
}

var fontStack = map[string]string{
	"geist":     `'Geist',system-ui,sans-serif`,
	"bricolage": `'Bricolage Grotesque','Geist',system-ui,sans-serif`,
	"mono":      `'Geist Mono',ui-monospace,monospace`,
	"serif":     `ui-serif,Georgia,'Times New Roman',serif`,
}

// Variables es el :root del tema: los colores (claro y oscuro si no hay fondo elegido) y la forma. Vale también como punto de
// partida de quien escribe su CSS.
func (t Theme) Variables() string {
	accent := t.Accent
	if accent == "" {
		accent = "#2f4fd0"
	}
	var b strings.Builder
	radius := map[string]string{"rectas": "0", "suaves": "10px", "redondas": "22px"}[t.Corners]
	line := map[string]string{"ninguno": "0", "finos": "1px", "marcados": "2px"}[t.Borders]
	gap := map[string]string{"compacta": "14px", "normal": "24px", "amplia": "40px"}[t.Density]
	fmt.Fprintf(&b, ":root{--jh-fuente:%s;--jh-radio:%s;--jh-borde:%s;--jh-hueco:%s;", fontStack[t.Font], radius, line, gap)
	if t.Background != "" {
		b.WriteString(palette(t.Background, accent) + "}")
		return b.String()
	}
	b.WriteString(palette("#ffffff", accent) + "}\n@media (prefers-color-scheme:dark){:root{" + palette("#111318", accent) + "}}")
	return b.String()
}

// Generate arma el HTML y el CSS del modo sin código.
func Generate(t Theme, blocks []Block) (string, string) { return GenerateFor(t, blocks, Blocks) }

// GenerateFor es Generate con la lista de bloques que admite el diseño.
func GenerateFor(t Theme, blocks []Block, allowed []string) (string, string) {
	t, blocks = ValidFor(t, blocks, allowed)
	var narrow, wide strings.Builder
	for _, bl := range blocks {
		b := &wide
		if bl.Narrow {
			b = &narrow
		}
		class := "jh-hueco"
		if bl.Boxed {
			class += " jh-caja"
		}
		if bl.Variant != "" {
			class += " jh-" + bl.Variant
		}
		fmt.Fprintf(b, "  <div class=\"%s\"><jh-%s></jh-%s></div>\n", class, bl.ID, bl.ID)
	}
	body := "<div class=\"jh-lienzo"
	if narrow.Len() == 0 {
		body += " jh-una"
	}
	body += "\">\n"
	if narrow.Len() > 0 {
		body += "<div class=\"jh-estrecha\">\n" + narrow.String() + "</div>\n"
	}
	body += "<div class=\"jh-ancha\">\n" + wide.String() + "</div>\n</div>\n"
	return body, t.Variables()
}

// Preset es un punto de partida que ya queda bien.
type Preset struct {
	ID, Name, Detail string
	Theme            Theme
	Blocks           []Block
}

// Presets son los temas de partida.
var Presets = []Preset{
	{"sobrio", "Sobrio", "Claro u oscuro según quien mira, una columna de datos y lo importante a lo ancho.", // idioma: no
		Theme{Font: "geist", Corners: "suaves", Borders: "finos", Density: "normal"}, DefaultBlocks()},
	{"escaparate", "Escaparate", "Fondo oscuro, letra grande y los proyectos como protagonistas.", // idioma: no
		Theme{Background: "#17121f", Accent: "#ffb454", Font: "bricolage", Corners: "redondas", Borders: "ninguno", Density: "amplia"},
		[]Block{{ID: "foto", Variant: "redonda"}, {ID: "fijados", Variant: "destacado", Boxed: true}, {ID: "readme"}, {ID: "calendario", Variant: "compacto", Boxed: true},
			{ID: "datos"}, {ID: "agentes"}}},
	{"taller", "Taller", "Monoespaciada, recto y denso: la actividad primero.", // idioma: no
		Theme{Background: "#f4f1e8", Accent: "#0f6b4f", Font: "mono", Corners: "rectas", Borders: "marcados", Density: "compacta"},
		[]Block{{ID: "calendario", Variant: "completo", Boxed: true}, {ID: "actividad", Variant: "detallada", Boxed: true}, {ID: "fijados", Variant: "lista", Boxed: true},
			{ID: "foto", Narrow: true, Variant: "cuadrada"}, {ID: "datos", Narrow: true}, {ID: "agentes", Narrow: true}, {ID: "insignias", Narrow: true}, {ID: "readme"}}},
}

// OrgDefaultBlocks es la colocación de partida de una organización.
func OrgDefaultBlocks() []Block {
	return []Block{
		{ID: "datos", Narrow: true}, {ID: "seguidores", Narrow: true}, {ID: "miembros", Narrow: true},
		{ID: "readme"}, {ID: "fijados"}, {ID: "proyectos"},
	}
}

// OrgPresets son los mismos temas, con los bloques de una organización.
var OrgPresets = []Preset{
	{"sobrio", "Sobrio", "Claro u oscuro según quien mira, una columna de datos y lo importante a lo ancho.", // idioma: no
		Presets[0].Theme, OrgDefaultBlocks()},
	{"escaparate", "Escaparate", "Fondo oscuro, letra grande y los proyectos como protagonistas.", // idioma: no
		Presets[1].Theme,
		[]Block{{ID: "datos"}, {ID: "fijados", Variant: "destacado", Boxed: true}, {ID: "readme"}, {ID: "proyectos"}, {ID: "miembros"}}},
	{"taller", "Taller", "Monoespaciada, recto y denso: los proyectos primero.", // idioma: no
		Presets[2].Theme,
		[]Block{{ID: "proyectos", Variant: "lista", Boxed: true}, {ID: "readme"}, {ID: "datos", Narrow: true}, {ID: "seguidores", Narrow: true},
			{ID: "miembros", Narrow: true}}},
}

// Base son los estilos de partida de los bloques. Van en una capa: cualquier regla de la persona los pisa sin !important.
const Base = `@layer jhbase{
*,*::before,*::after{box-sizing:border-box}
body{margin:0;padding:var(--jh-hueco);background:var(--jh-fondo);color:var(--jh-texto);font:15px/1.55 var(--jh-fuente);overflow-wrap:anywhere}
a{color:var(--jh-acento)}
img{max-width:100%;height:auto}
h1,h2,h3{line-height:1.2;margin:0 0 .5em;text-wrap:balance}
h2{font-size:1.05rem}
ul{padding-left:1.2em}
pre,table{overflow-x:auto;max-width:100%}
pre{padding:12px;background:var(--jh-panel);border-radius:var(--jh-radio)}
table{display:block;border-collapse:collapse}
td,th{border:1px solid var(--jh-linea);padding:4px 10px;text-align:left}
.jh-lienzo{display:grid;grid-template-columns:minmax(0,17rem) minmax(0,1fr);gap:calc(var(--jh-hueco)*1.5);align-items:start;max-width:76rem;margin:0 auto}
.jh-lienzo.jh-una{grid-template-columns:minmax(0,1fr);max-width:56rem}
.jh-estrecha,.jh-ancha{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--jh-hueco);min-width:0}
.jh-caja{border:var(--jh-borde) solid var(--jh-linea);background:var(--jh-panel);border-radius:var(--jh-radio);padding:var(--jh-hueco)}
.jh-hueco:empty{display:none}
.jh-lista-limpia{list-style:none;margin:0;padding:0;display:grid;gap:8px}
.jh-proyectos{list-style:none;margin:0;padding:0;display:grid;gap:12px;grid-template-columns:repeat(auto-fit,minmax(min(100%,16rem),1fr))}
.jh-proyecto{border:var(--jh-borde) solid var(--jh-linea);border-radius:var(--jh-radio);padding:14px}
/* El relleno solo en el modo sin código: con CSS propio no hay colores que no se hayan elegido. */
.jh-lienzo .jh-proyecto{background:var(--jh-panel)}
.jh-caja .jh-proyecto{background:var(--jh-fondo)}
.jh-proyecto a{font-weight:600;text-decoration:none}
.jh-proyecto p{margin:.3em 0 0;color:var(--jh-texto-2)}
.jh-lista .jh-proyectos{grid-template-columns:minmax(0,1fr);gap:0}
.jh-lista .jh-proyecto{border-width:var(--jh-borde) 0 0;border-radius:0;padding:10px 0;background:none}
.jh-destacado .jh-proyecto:first-child{grid-column:1/-1;font-size:1.3rem;padding:24px}
.jh-foto-img{display:block;width:100%;max-width:17rem;aspect-ratio:1;object-fit:cover;border-radius:50%}
.jh-cuadrada .jh-foto-img{border-radius:var(--jh-radio)}
.jh-pequena .jh-foto-img{max-width:6rem}
.jh-una .jh-foto-img{max-width:10rem}
.jh-tenue{color:var(--jh-texto-2);font-size:.9em}
.jh-motivo{display:block;margin:0}
/* Lo último es lo que importa: al no caber, se abre por el final. */
.jh-calendario{overflow-x:auto;direction:rtl}
.jh-calendario svg{direction:ltr}
.jh-calendario svg{display:block;width:100%;min-width:36rem;height:auto}
.jh-compacto .jh-calendario{direction:ltr}
.jh-compacto .jh-calendario svg{min-width:0;max-width:30rem}
.jh-calendario text{font:9px var(--jh-fuente);fill:var(--jh-texto-2)}
.cal-n0{fill:var(--jh-linea)}
.cal-n1{fill:color-mix(in oklab,var(--jh-acento) 42%,var(--jh-fondo))}
.cal-n2{fill:color-mix(in oklab,var(--jh-acento) 62%,var(--jh-fondo))}
.cal-n3{fill:color-mix(in oklab,var(--jh-acento) 80%,var(--jh-fondo))}
.cal-n4{fill:var(--jh-acento)}
.jh-resumida .jh-motivo{display:none}
button,.jh-readme svg.i{display:none}
@media (max-width:760px){.jh-lienzo{grid-template-columns:minmax(0,1fr)}}
}
`
