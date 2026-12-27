package md

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/idioma"
)

// RichOptions son los ajustes de un render de conversación que cambian de un texto a otro.
type RichOptions struct {
	Ctx context.Context // de quién es la pintada, para repartir el pintor; sin él, del servidor
	// IDPrefix se antepone a los ids que genera el texto (las notas al pie), para que dos comentarios de la misma
	// página no repitan ids. Vacío los deja sin prefijo.
	IDPrefix string
	// Tasks, si no es nil, vuelve marcables las casillas `- [ ]`: cada una sale como un botón de envío ligado a un
	// formulario que el propio HTML trae al final.
	Tasks *TaskForm
	// Subs son los sub-issues del issue cuya descripción se pinta: la casilla que empieza por «#N» de uno de ellos se ve marcada
	// según su estado, sin tocar el texto. Lista ordenada por número (y no un mapa): la petición al pintor es la clave de su caché.
	Subs []SubTask
	// Suggest, si no es nil, vuelve un cambio sugerido cada bloque ```suggestion (solo tiene sentido en un comentario por línea).
	Suggest *Suggest
	// Wiki, si no es nil, activa los enlaces `[[Título]]` y resuelve las direcciones relativas contra la wiki (wiki.go).
	Wiki *WikiLinks
	// Lang es el idioma de los rótulos de las casillas; lo pone RenderRichWith a partir de Ctx (que no viaja al pintor).
	Lang idioma.Lengua
}

// SubTask es un sub-issue para pintar la casilla que lo nombra.
type SubTask struct {
	N      uint64
	Closed bool
}

// SubState busca el sub-issue número n en la lista; ok dice si está.
func SubState(subs []SubTask, n uint64) (closed, ok bool) {
	for _, s := range subs {
		if s.N == n {
			return s.Closed, true
		}
	}
	return false, false
}

// TaskForm describe el formulario con el que se marcan las casillas de un texto.
type TaskForm struct {
	ID     string // id del <form> que se emite («tarea-<id del comentario>»)
	Action string // URL del POST que alterna una casilla
	Rev    int    // revisión del texto mostrado: el servidor rechaza el envío si el texto ya cambió
	// Convert, si no está vacío, pone en cada casilla sin marcar un botón que la envía ahí para volverla sub-issue.
	Convert string
}

var (
	keyLinker = parser.NewContextKey()
	keyTokens = parser.NewContextKey()
	keyOpts   = parser.NewContextKey()
)

// docOpts es el nombre del atributo del documento donde las transformaciones dejan los ajustes para los renderizadores.
const docOpts = "jighub.opts"

type richState struct {
	RichOptions
	tasks       int // casillas marcables pintadas
	suggestions int // bloques suggestion pintados
}

// said es el contexto en el que se escriben los rótulos.
func (st *richState) said() context.Context {
	return idioma.Con(context.Background(), string(st.Lang))
}

// stateOf recupera los ajustes del render desde cualquier nodo.
func stateOf(n ast.Node) *richState {
	if doc := n.OwnerDocument(); doc != nil {
		if v, ok := doc.AttributeString(docOpts); ok {
			if st, ok := v.(*richState); ok {
				return st
			}
		}
	}
	return nil
}

// optsTransformer pasa los ajustes del contexto al documento, donde los renderizadores sí llegan.
type optsTransformer struct{}

func (optsTransformer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	if st, ok := pc.Get(keyOpts).(*richState); ok {
		doc.SetAttributeString(docOpts, st)
	}
}

func footnotePrefix(n ast.Node) []byte {
	st := stateOf(n)
	if st == nil || st.IDPrefix == "" {
		return nil
	}
	// El render de las notas escribe el prefijo tal cual: solo pasan las letras, los números y el guion.
	out := make([]byte, 0, len(st.IDPrefix))
	for i := 0; i < len(st.IDPrefix); i++ {
		if c := st.IDPrefix[i]; isAlnum(c) || c == '-' || c == '_' {
			out = append(out, c)
		}
	}
	return out
}

type richExtension struct{}

func (richExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(util.Prioritized(detailsParser{}, 650)),
		mathParsers(),
		mathInlineParsers(),
		parser.WithInlineParsers(util.Prioritized(wikiParser{}, 199)), // antes que los enlaces (200)
		parser.WithASTTransformers(
			util.Prioritized(optsTransformer{}, 100),
			util.Prioritized(alertTransformer{}, 800),
			util.Prioritized(urlTransformer{}, 850),
			util.Prioritized(wikiTransformer{}, 855),
			util.Prioritized(imageTransformer{}, 860),
			util.Prioritized(emojiTransformer{}, 950),
			util.Prioritized(taskTransformer{}, 960),
			util.Prioritized(colorTransformer{}, 970),
		),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(blockRenderer{}, 400),
		util.Prioritized(colorRenderer{}, 400),
	))
}

// Para conversaciones: sin ids de encabezado (se repetirían entre comentarios de una misma página), saltos de línea duros,
// y encima de GFM: notas al pie, referencias, alertas, desplegables, emoji, casillas marcables y código resaltado.
var rich = goldmark.New(
	goldmark.WithExtensions(
		extension.GFM,
		noRawHTML{},
		extension.NewFootnote(
			extension.WithFootnoteIDPrefixFunction(footnotePrefix),
			extension.WithFootnoteLinkTitle("Ir a la nota ^^"),                                                                            // idioma: no: se traduce al pintar (EnIdioma)
			extension.WithFootnoteBacklinkTitle("Volver al texto"),                                                                        // idioma: no: se traduce al pintar (EnIdioma)
			extension.WithFootnoteBacklinkHTML(`<span aria-hidden="true">&#x21a9;&#xfe0e;</span><span class="sr">Volver al texto</span>`), // idioma: no: se traduce al pintar (EnIdioma)
		),
		refExtension{},
		autolinkExtension{},
		richExtension{},
	),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

// RenderRich convierte el markdown de un comentario o descripción en HTML seguro: sin HTML crudo, sin enlaces
// javascript:, con `@12`, `#7`, `proyecto@3` y `@usuario` resueltos por linker (puede ser nil). Los enlaces externos
// llevan rel="noopener noreferrer nofollow ugc". Admite además alertas (`> [!NOTE]`), desplegables (`:::details`), notas
// al pie, emoji (`:tada:`), código resaltado, fórmulas (`$…$`, `$$…$$`, ```math, como MathML), URLs pegadas de este jighub
// y casillas de tareas de solo lectura; para que
// las casillas se puedan marcar, RenderRichWith.
func RenderRich(src []byte, l Linker) (string, error) { return RenderRichWith(src, l, RichOptions{}) }

// renderRichWithHere es RenderRichWith en este proceso (ver aparte.go).
func renderRichWithHere(src []byte, l Linker, o RichOptions) (string, error) {
	return bounded(src, "", func() (string, error) { return renderRich(src, l, o) })
}

func renderRich(src []byte, l Linker, o RichOptions) (string, error) {
	var st *richState
	out, doc, rest, err := convertDoc(rich, src, "", func() parser.Context {
		pc := parser.NewContext()
		if l != nil {
			pc.Set(keyLinker, l)
		}
		if a, ok := l.(Autolinker); ok {
			pc.Set(keyAutolinks, a.Autolinks())
		}
		st = &richState{RichOptions: o}
		pc.Set(keyOpts, st)
		return pc
	})
	if err != nil {
		return "", err
	}
	out = strings.ReplaceAll(out, `<a href="http`, `<a rel="noopener noreferrer nofollow ugc" href="http`) + rest
	if o.Tasks != nil && st.tasks > 0 {
		out += `<form class="tareas-form" id="` + escAttr(o.Tasks.ID) + `" method="post" action="` + escAttr(o.Tasks.Action) +
			`"><input type="hidden" name="rev" value="` + strconv.Itoa(o.Tasks.Rev) + `"></form>`
	}
	return out, missed(doc)
}

func escAttr(s string) string { return string(util.EscapeHTML([]byte(s))) }

// origin es el origen de este jighub («https://jighub.example»), para reconocer sus URLs pegadas.
var origin atomic.Pointer[string]

// SetOrigin dice cuál es el origen de este jighub. Sin él, las URLs pegadas se quedan como enlaces normales.
func SetOrigin(base string) {
	o := originOf(base)
	if o == "" {
		origin.Store(nil)
		return
	}
	origin.Store(&o)
}

// imageTransformer manda las imágenes de fuera de un comentario o una descripción por el proxy de jighub.
type imageTransformer struct{}

func (imageTransformer) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if img, ok := n.(*ast.Image); ok && entering {
			if d := string(img.Destination); external(d) {
				img.Destination = []byte(proxied(absolute(d)))
			}
		}
		return ast.WalkContinue, nil
	})
}
