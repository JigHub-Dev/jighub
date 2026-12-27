package md

// Topes del markdown ajeno. goldmark no se puede interrumpir y tiene casos cuadráticos (delimitadores sin pareja, contenedores
// anidados en una línea, `:::` sin cerrar), una bomba de memoria (una tabla rellena cada fila hasta el ancho de la cabecera:
// miles de columnas por miles de filas) y otra de salida (cada `[a]` repite entero el destino y el título de su definición).
// Hay cuatro barreras:
//
//   1. tooCostly mira el texto antes de analizarlo, en una pasada.
//   2. linkBudget, ya con el árbol, acota lo que suman los enlaces antes de que nadie los reescriba o los pinte.
//   3. cappedWriter corta la salida mientras se escribe, no después.
//   4. Se analizan y pintan muy pocos documentos a la vez.
//
// Lo que pase de un tope no se pinta: se enseña su principio como texto plano y se dice. La hondura (hondura.go) es aparte:
// se pinta hasta donde cabe y solo el resto sale como texto.
//
// Memoria: un documento admitido tiene como mucho maxSource bytes, maxLines líneas y maxContainerTotal marcas de cita o de
// lista, así que su árbol no pasa de unas 300 000 nodos (~60 MB); la salida, de maxOutput (8 MiB, ~50 MB con sus copias).
// Con 2 pintados y 1 análisis a la vez son unos 350 MB en el peor caso, dentro de los 768 MB del servidor.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	maxSource = 512 << 10 // bytes de un documento
	maxLines  = 40_000
	// maxDelimiters son los caracteres que hacen al analizador buscar pareja hacia delante o hacia atrás.
	maxDelimiters     = 20_000
	maxContainers     = 50      // marcas de cita o de lista seguidas al principio de una línea
	maxContainerTotal = 100_000 // y en todo el documento
	maxFences         = 200     // líneas que abren o cierran un bloque `:::`
	maxFootnotes      = 500     // referencias y definiciones de notas al pie
	maxTableCells     = 100_000 // columnas de la tabla más ancha por líneas del documento
)

const (
	// Destino más título: de un enlace o imagen, y lo que la suma de todos puede pasar del tamaño del documento (que es lo que
	// añaden las referencias repetidas: un enlace escrito en el sitio ya está contado en el texto).
	maxLinkBytes = 16 << 10
	linkSlack    = 16 << 10

	// La salida no pasa de 8 veces la entrada, con un mínimo para textos cortos y un máximo para todos. El MathML de las
	// fórmulas y el código resaltado, que salen de su propio texto y tienen sus topes, suman aparte.
	minOutput = 256 << 10
	maxOutput = 8 << 20

	maxPlain = 64 << 10 // lo que se enseña de un texto que no se pinta
)

const (
	renderWait  = 5 * time.Second
	analyzeWait = 20 * time.Second
)

// renderSlots limita cuántos documentos se pintan a la vez; analysisSlots, cuántos se analizan
// para sacar sus referencias o casillas. Van aparte porque se analiza al guardar, con una transacción abierta, y no debe
// esperar detrás de quien pinta (que consulta la base).
var (
	renderSlots   = tope.New(2, 2, renderWait)
	analysisSlots = tope.New(1, 1, analyzeWait)
)

// tooCostly dice si un documento pasa de los topes, con una pasada lineal.
func tooCostly(src []byte) bool {
	if len(src) > maxSource {
		return true
	}
	delimiters := 0
	for _, c := range src {
		switch c {
		case '[', ']', '*', '_', '~', '<', '`', '$', '(':
			delimiters++
		}
	}
	if delimiters > maxDelimiters || bytes.Count(src, []byte("[^")) > maxFootnotes {
		return true
	}
	lines, columns, fences, total, above := 0, 0, 0, 0, 0
	for rest := src; len(rest) > 0; {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = nil
		}
		lines++
		n := containers(line)
		total += n
		if n > maxContainers || lines > maxLines || total > maxContainerTotal {
			return true
		}
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t>"), []byte(":::")) {
			fences++
		}
		// La fila que separa la cabecera («|---|:-:|») dice cuántas columnas tiene la tabla. goldmark crea además todas las celdas de
		// la cabecera (la línea de encima) antes de ver que no casan, aunque la separadora no lleve «|» (`:-`).
		pipes := bytes.Count(line, []byte("|"))
		if max(pipes, above) > 0 && bytes.IndexByte(line, '-') >= 0 && len(bytes.Trim(line, "|:- \t\r\f\v>*+.)0123456789")) == 0 {
			columns = max(columns, pipes+1, above+1)
		}
		above = pipes
	}
	return fences > maxFences || columns*lines > maxTableCells
}

// containers cuenta las marcas de cita, de lista y de definición de nota al pie seguidas al principio de una línea
// (`> > - - 1. [^a]: x`): tras cada una, goldmark vuelve a buscar contenedores en el resto de la línea.
func containers(line []byte) int {
	n := 0
	for i := 0; i < len(line) && n <= maxContainers; {
		switch c := line[i]; {
		case c == ' ' || c == '\t':
			i++
		case c == '>':
			n++
			i++
		case c == '[':
			skip := footnoteOpener(line[i:])
			if skip == 0 {
				return n
			}
			n++
			i += skip
		case (c == '-' || c == '*' || c == '+') && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == '\t'):
			n++
			i += 2
		case c >= '0' && c <= '9':
			j := i
			for j < len(line) && j-i < 10 && line[j] >= '0' && line[j] <= '9' {
				j++
			}
			if j+1 < len(line) && (line[j] == '.' || line[j] == ')') && (line[j+1] == ' ' || line[j+1] == '\t') {
				n++
				i = j + 2
				continue
			}
			return n
		default:
			return n
		}
	}
	return n
}

// footnoteOpener mide el «[^etiqueta]:» que abre una definición de nota al pie tal como lo reconoce goldmark (etiqueta de
// hasta 999 bytes, sin corchetes sin escapar y no en blanco); 0 si line no empieza por uno.
func footnoteOpener(line []byte) int {
	if len(line) < 2 || line[0] != '[' || line[1] != '^' {
		return 0
	}
	label := line[2:min(len(line), 2+999)]
	end := util.FindClosure(label, '[', ']', false, false) //nolint:staticcheck // el mismo que usa goldmark
	if end < 0 || 2+end+1 >= len(line) || line[2+end+1] != ':' || util.IsBlank(label[:end]) {
		return 0
	}
	return 2 + end + 2
}

// ---------- cortar a mitad ----------

// overLimit es el pánico con el que se abandona un análisis o un pintado que pasa de un tope: goldmark no mira los errores de
// escritura, así que no hay otra forma de pararlo. Solo guard lo recoge.
type overLimit struct{}

// guard ejecuta f; false si se abandonó por pasar de un tope.
func guard(f func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, over := r.(overLimit); !over {
				panic(r)
			}
			ok = false
		}
	}()
	f()
	return true
}

// linkBudget es la primera transformación: topa lo que suman destino y título en todos sus usos antes de las que los reescriben (cada una copia el suyo en cada uso).
type linkBudget struct{}

func (linkBudget) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	left := len(reader.Source()) + linkSlack
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		size := 0
		switch v := n.(type) {
		case *ast.Link:
			size = len(v.Destination) + len(v.Title)
		case *ast.Image:
			size = len(v.Destination) + len(v.Title)
		}
		if left -= size; size > maxLinkBytes || left < 0 {
			panic(overLimit{})
		}
		return ast.WalkContinue, nil
	})
}

type limitsExtension struct{}

func (limitsExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(util.Prioritized(depthGuard{}, 0)),
		parser.WithASTTransformers(util.Prioritized(linkBudget{}, 0)),
	)
}

// Limits es la extensión que todo motor de markdown ajeno lleva.
var Limits goldmark.Extender = limitsExtension{}

// cappedWriter es la salida de un pintado: no crece más de max bytes. Implementa util.BufWriter, así que goldmark escribe en él
// sin un búfer intermedio.
type cappedWriter struct {
	b   strings.Builder
	max int
}

func newCapped(source int) *cappedWriter {
	return &cappedWriter{max: min(max(8*source, minOutput), maxOutput)}
}

// grow hace sitio para n bytes que no cuentan contra la proporción (fórmulas y código), sin pasar de maxOutput.
func grow(w util.BufWriter, n int) {
	if c, ok := w.(*cappedWriter); ok {
		c.max = min(c.max+n, maxOutput)
	}
}

func (w *cappedWriter) room(n int) {
	if w.b.Len()+n > w.max {
		panic(overLimit{})
	}
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	w.room(len(p))
	return w.b.Write(p)
}

func (w *cappedWriter) WriteString(s string) (int, error) {
	w.room(len(s))
	return w.b.WriteString(s)
}

func (w *cappedWriter) WriteByte(c byte) error {
	w.room(1)
	return w.b.WriteByte(c)
}

func (w *cappedWriter) WriteRune(r rune) (int, error) {
	w.room(utf8.UTFMax)
	return w.b.WriteRune(r)
}

func (w *cappedWriter) Available() int { return w.max - w.b.Len() }
func (w *cappedWriter) Buffered() int  { return w.b.Len() }
func (w *cappedWriter) Flush() error   { return nil }

// convert es el único Convert de este paquete: con la salida cortada en su tope y el árbol en el de hondura. rest es lo
// que no cupo, ya como texto: va detrás de out, sin pasar por los retoques del HTML. full es dónde verlo entero.
func convert(m goldmark.Markdown, src []byte, full string, context func() parser.Context) (out, rest string, err error) {
	out, _, rest, err = convertDoc(m, src, full, context)
	return out, rest, err
}

// convertDoc es convert y además devuelve el árbol, con lo que el pintado haya apuntado en él.
func convertDoc(m goldmark.Markdown, src []byte, full string, context func() parser.Context) (out string, doc ast.Node, rest string, err error) {
	doc, shown := parseCapped(m.Parser(), src, context)
	w := newCapped(shown)
	if err := m.Renderer().Render(w, src[:shown:shown], doc); err != nil {
		return "", nil, "", err
	}
	return w.b.String(), doc, restAsText(src, shown, full), nil
}

// TooCostly dice si un documento pasa de los topes de entrada: sale como texto sin analizarse.
func TooCostly(src []byte) bool { return tooCostly(src) }

// ---------- texto plano ----------

// PlainNotice es lo que se dice de un documento que no se pinta.
const PlainNotice = "Este texto es demasiado grande o costoso de pintar: se muestra sin formato." // idioma: no: se traduce al pintar (EnIdioma)

const busyNotice = "El servidor está ocupado y no pudo pintar este texto: recarga en unos segundos." // idioma: no: se traduce al pintar (EnIdioma)

// ErrBusy acompaña al texto plano cuando no hubo hueco para pintar: no se debe guardar en una caché.
var ErrBusy = errors.New("no hay hueco para pintar") // idioma: no: registro y caché

// ErrNoColor acompaña a un README pintado entero salvo algo (el color de un bloque, por falta de hueco, o su HTML escrito a
// mano): lo que llega sirve, pero no se debe guardar (es un ErrBusy).
var ErrNoColor = fmt.Errorf("código sin colorear: %w", ErrBusy) // idioma: no: registro y caché

// errNoHTML es el ErrNoColor de un README que salió sin su HTML escrito a mano.
var errNoHTML = fmt.Errorf("sin el HTML del documento: %w", ErrNoColor) // idioma: no: registro y caché

// errLate es el ErrNoColor de un texto con fórmulas que no dio tiempo a dibujar (texTimeout, maxTexTime): otra vez pueden salir.
var errLate = fmt.Errorf("fórmulas sin dibujar: %w", ErrNoColor) // idioma: no: registro y caché

// errUndrawn es el ErrNoColor de un texto cuyas fórmulas no le caben a la visita sin sesión que lo pide.
var errUndrawn = fmt.Errorf("fórmulas sin dibujar para una visita: %w", ErrNoColor) // idioma: no: registro y caché

// undrawnNotice va delante de un texto así.
const undrawnNotice = "<p><small>Las fórmulas no se dibujaron y se muestran como texto.</small></p>\n" // idioma: no: se traduce al pintar (EnIdioma)

// errSlow es el ErrNoColor de un texto con código que no dio tiempo a colorear.
var errSlow = fmt.Errorf("código sin colorear por tiempo: %w", ErrNoColor) // idioma: no: registro y caché

// missed es lo que a lo pintado de doc le faltó por el momento; nil si nada. Las fórmulas sin dibujar para una visita van
// junto con lo demás que falte: eso decide cuánto se guarda la página.
func missed(doc ast.Node) error {
	later := missedLater(doc)
	switch {
	case !mathUndrawn(doc):
		return later
	case later == nil:
		return errUndrawn
	}
	return errors.Join(errUndrawn, later)
}

// missedLater es lo que faltó por sitio o por tiempo y otra vez puede salir.
func missedLater(doc ast.Node) error {
	if _, noColor := doc.AttributeString(attrNoColor); noColor {
		return ErrNoColor
	}
	if mathLate(doc) {
		return errLate
	}
	if _, slow := doc.AttributeString(attrSlow); slow {
		return errSlow
	}
	return nil
}

// waitingMark abre el texto plano de cuando no hubo sitio. Nadie más escribe ese atributo: lo de una persona sale escapado y
// su HTML no lleva data-*.
const waitingMark = "<p data-espera>"

// Waiting dice si lo pintado es el texto plano de cuando no hubo sitio: la página puede volver a pedirlo.
func Waiting(out string) bool { return strings.HasPrefix(out, waitingMark) }

// plain enseña el principio de un texto tal cual. full, si no está vacío, es dónde verlo entero.
func plain(src []byte, notice, full string) string {
	open := "<p>"
	if notice == busyNotice {
		open = waitingMark
	}
	if len(src) > maxPlain {
		src = src[:maxPlain]
		notice += " Solo se ve el principio." // idioma: no: se traduce al pintar (EnIdioma)
	}
	if full != "" {
		notice += ` <a href="` + html.EscapeString(full) + `">Ver el archivo completo</a>` // idioma: no: se traduce al pintar (EnIdioma)
	}
	return open + notice + `</p>` + preText(src)
}

// preText es el principio de src (maxPlain como mucho) tal cual, en un bloque.
func preText(src []byte) string {
	src = src[:min(len(src), maxPlain)]
	return `<pre tabindex="0"><code>` + html.EscapeString(string(bytes.ToValidUTF8(src, nil))) + `</code></pre>`
}

// ---------- entrada con hueco ----------

// bounded pinta src con render si cabe en los topes y hay hueco; si no, lo devuelve como texto.
func bounded(src []byte, full string, render func() (string, error)) (string, error) {
	if tooCostly(src) {
		return plain(src, PlainNotice, full), nil
	}
	release, ok := renderSlots.Acquire(context.Background())
	if !ok {
		return plain(src, busyNotice, full), ErrBusy
	}
	defer release()
	var out string
	var err error
	if !guard(func() { out, err = render() }) {
		return plain(src, PlainNotice, full), nil
	}
	return out, err
}

// analyze ejecuta f, que analiza src, con los mismos topes; false si no se hizo.
func analyze(src []byte, f func()) bool {
	if tooCostly(src) {
		return false
	}
	release, ok := analysisSlots.Acquire(context.Background())
	if !ok {
		return false
	}
	defer release()
	return guard(f)
}

// ConvertForReading convierte con un motor de fuera (que lleva Limits) para sacar texto y direcciones del resultado, que no se
// enseña a nadie. ok es false si pasa de los topes.
func ConvertForReading(m goldmark.Markdown, src []byte) (out string, ok bool) {
	var err error
	if !analyze(src, func() { out, _, err = convert(m, src, "", newContext) }) || err != nil {
		return "", false
	}
	return out, true
}

// ---------- idioma ----------

// Lo que md pone en una página sale en español, porque se pinta una vez y se guarda para todos: EnIdioma lo traduce al
// servirlo. Cada fragmento lleva su marcado, para no tocar lo que escribió una persona.
var inEnglish = sync.OnceValue(func() *strings.Replacer {
	en := idioma.Con(context.Background(), string(idioma.EN))
	var pairs []string
	add := func(t idioma.Texto, before, after string) {
		pairs = append(pairs, before+t.En(idioma.ES)+after, before+t.T(en)+after)
	}
	add(textos.ProyectoBaseBCarOculto, `<span class="car-oculto" title="`, `">`)
	add(textos.ProyectoBaseBCodigoCopiado, `" data-copiado="`, "")
	copyES := ` aria-label="` + textos.ProyectoBaseBCopiarBloque.En(idioma.ES) + `">` + textos.ComunCopiar.En(idioma.ES) + `</button></div>`
	copyEN := ` aria-label="` + textos.ProyectoBaseBCopiarBloque.T(en) + `">` + textos.ComunCopiar.T(en) + `</button></div>`
	pairs = append(pairs, copyES, copyEN)
	add(textos.ProyectoBaseBFormulaFallo, `<span class="formula-fallo" title="`, `">`)
	for icon, t := range map[string]idioma.Texto{"info": textos.ProyectoBaseBAlertaNota, "lightbulb": textos.ProyectoBaseBAlertaConsejo,
		"message-square-warning": textos.ProyectoBaseBAlertaImportante, "triangle-alert": textos.ProyectoBaseBAlertaAviso,
		"octagon-alert": textos.ProyectoBaseBAlertaPrecaucion} {
		add(t, `#`+icon+`"></use></svg><span>`, `</span></p>`)
	}
	for _, t := range textos.ProyectoBaseBEmoji {
		add(t, `<span class="emoji" role="img" aria-label="`, `">`)
	}
	add(textos.ProyectoBaseBDetalles, `<details class="desplegable"><summary>`, `</summary>`)
	add(textos.ProyectoBaseBVerOriginal, `<details><summary>`, `</summary>`)
	for _, t := range []idioma.Texto{textos.ProyectoBaseBTextoGrande, textos.ProyectoBaseBTextoOcupado, textos.ProyectoBaseBTextoHondo,
		textos.ProyectoBaseBSinFormato} {
		add(t, "<p>", "")
	}
	add(textos.ProyectoBaseBTextoOcupado, waitingMark, "")
	add(textos.ProyectoBaseBSoloPrincipio, " ", "</p>")
	add(textos.ProyectoBaseBSoloPrincipio, " ", ` <a href="`)
	add(textos.ProyectoBaseBVerArchivo, `">`, `</a></p>`)
	add(textos.ProyectoBaseBSinFormulas, "<p><small>", "</small></p>")
	add(textos.ProyectoBaseBIrNota, `title="`, " ")
	add(textos.ProyectoBaseBVolverTexto, `title="`, `"`)
	add(textos.ProyectoBaseBVolverTexto, `<span class="sr">`, `</span>`)
	add(textos.ProyectoBaseBSinAnalizar, "<p>", "</p>")
	return strings.NewReplacer(pairs...)
})

// EnIdioma traduce al idioma de ctx lo que md puso en page: avisos, títulos y rótulos. Lo de la persona no cambia.
func EnIdioma(ctx context.Context, page string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return page
	}
	return inEnglish().Replace(page)
}
