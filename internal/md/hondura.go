package md

// Tope de hondura. goldmark recorre en cada renglón todos los bloques que siguen abiertos: el coste es hondura por
// renglones, y la sangría acumula niveles de un renglón a otro sin que lo vean las cuentas de tooCostly. Lo que entraría
// más hondo que maxOpenBlocks no se analiza: desde ese renglón, el documento sale como texto.

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const (
	maxOpenBlocks = 100 // bloques unos dentro de otros: 50 niveles de lista (lista y elemento) o 100 citas
	// El corte cambia lo que un `$$` anterior ve por delante, y eso puede destapar otro renglón demasiado hondo antes.
	maxReparses = 3
)

// tooDeep es el pánico con el que depthGuard abandona el análisis; line es donde empieza el renglón que no cabe.
type tooDeep struct{ line int }

// depthGuard es un analizador de bloques que no abre nada. Lleva Trigger con todo lo que abre un contenedor y la prioridad
// más alta: sin Trigger, goldmark lo probaría el último y no vería un desplegable.
type depthGuard struct{}

var containerStarts = []byte("-+*0123456789>:[")

func (depthGuard) Trigger() []byte { return containerStarts }

func (depthGuard) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	// Los abiertos incluyen a todos los de encima de parent (y, a mitad de renglón, los que van a cerrarse): solo si ya son
	// tantos hace falta contar.
	if len(pc.OpenedBlocks()) >= maxOpenBlocks {
		depth := 0
		for n := parent; n.Parent() != nil; n = n.Parent() {
			depth++
		}
		if depth >= maxOpenBlocks {
			_, at := reader.Position()
			panic(tooDeep{bytes.LastIndexByte(reader.Source()[:at.Start], '\n') + 1})
		}
	}
	return nil, parser.NoChildren
}

func (depthGuard) Continue(ast.Node, text.Reader, parser.Context) parser.State { return parser.Close }
func (depthGuard) Close(ast.Node, text.Reader, parser.Context)                 {}
func (depthGuard) CanInterruptParagraph() bool                                 { return true }
func (depthGuard) CanAcceptIndentedLine() bool                                 { return true }

func newContext() parser.Context { return parser.NewContext() }

// parseCapped analiza src hasta donde cabe: shown es cuánto entró en el árbol, que es el de src[:shown]. context da un
// contexto sin usar en cada intento.
func parseCapped(p parser.Parser, src []byte, context func() parser.Context) (doc ast.Node, shown int) {
	shown = len(src)
	for attempt := 0; ; attempt++ {
		if attempt == maxReparses {
			shown = 0
		}
		doc, cut := parseUpTo(p, src[:shown:shown], context())
		if cut < 0 {
			return doc, shown
		}
		shown = cut
	}
}

// parseUpTo analiza src; cut es -1, o el renglón en el que hubo que dejarlo.
func parseUpTo(p parser.Parser, src []byte, pc parser.Context) (doc ast.Node, cut int) {
	defer func() {
		if r := recover(); r != nil {
			deep, ok := r.(tooDeep)
			if !ok {
				panic(r)
			}
			doc, cut = nil, deep.line
		}
	}()
	return p.Parse(text.NewReader(src), parser.WithContext(pc)), -1
}

// depthNotice va donde se corta: lo de encima sí tiene formato (un README, un comentario, una nota).
const depthNotice = "Desde aquí hay demasiados bloques unos dentro de otros (listas, citas o desplegables): el resto se muestra sin formato." // idioma: no: se traduce al pintar (EnIdioma)

// unpaintedMark abre lo que no entró en el árbol: el resto sin formato y «Ver el texto original», que es el markdown crudo, con
// lo que la página no enseña en otro texto (comentarios HTML, destinos de enlaces, texto alternativo). Lo ve quien lee la página,
// no quien pide solo lo visible (Painted). Nadie más escribe ese atributo: lo de una persona sale escapado y su HTML no lleva
// data-*. Sin el «>», por si algo lo reescribe como data-sin-pintar="".
const unpaintedMark = "<div data-sin-pintar"

// Painted devuelve lo pintado de page sin lo que no se pintó con formato; cut dice si había algo así. Es lo que miran quienes
// deciden qué ve una persona: lo que se le pasa a un agente y si un texto esconde algo.
func Painted(page string) (painted string, cut bool) {
	head, rest, cut := strings.Cut(page, unpaintedMark)
	if !cut {
		return page, false
	}
	_, tail, _ := strings.Cut(rest, "</div>") // dentro va escapado: el primero es el suyo
	return head + tail, true
}

// restAsText es lo que no entró en el árbol, como texto sin formato, y con dónde ver el original: el archivo, si full lo
// dice; si no (un comentario, una nota), el texto entero aquí mismo, plegado. "" si entró todo.
func restAsText(src []byte, shown int, full string) string {
	if shown >= len(src) {
		return ""
	}
	out := unpaintedMark + ">" + plain(src[shown:], depthNotice, full)
	if full == "" {
		out += "<details><summary>Ver el texto original</summary>" + preText(src) + "</details>" // idioma: no: se traduce al pintar (EnIdioma)
	}
	return out + "</div>"
}
