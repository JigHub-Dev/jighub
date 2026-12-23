package md

import (
	"errors"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"

	"jighub/internal/highlight"
)

// El motor de los README: markdown de GitHub con alertas, desplegables, notas al pie, emoji, fórmulas y código resaltado. Su
// HTML crudo se reduce a texto (crudo.go) salvo en el proceso pintor, que pinta lo permitido (html.go). Sin saltos de línea duros, como en GitHub: una fila de insignias escrita en varias
// líneas queda en una sola.
var readmeEngine = goldmark.New(
	goldmark.WithExtensions(extension.GFM, noRawHTML{}, extension.NewFootnote(extension.WithFootnoteIDPrefix(idPrefix)), autolinkExtension{}),
	goldmark.WithParserOptions(
		parser.WithAutoHeadingID(),
		parser.WithBlockParsers(util.Prioritized(detailsParser{}, 650)),
		mathParsers(),
		mathInlineParsers(),
		parser.WithASTTransformers(
			util.Prioritized(mathTransformer{}, 100),
			util.Prioritized(demoteHeadings{}, 50),
			util.Prioritized(tocTransformer{}, 60),
			util.Prioritized(alertTransformer{}, 800),
			util.Prioritized(readmeLinks{}, 870),
			util.Prioritized(emojiTransformer{}, 950),
		),
	),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(blockRenderer{}, 400), util.Prioritized(videoRenderer{}, 410))),
)

// renderReadmeHere es RenderReadme en este proceso (ver aparte.go): el HTML escrito a mano queda como texto.
func renderReadmeHere(src []byte, o HTMLOptions) (string, error) {
	return bounded(src, o.Full, func() (string, error) { return renderReadme(src, o, nil) })
}

// renderReadme pinta el documento. Con user, además pinta su HTML (html.go): solo en el proceso pintor.
func renderReadme(src []byte, o HTMLOptions, user *userHTML) (string, error) {
	out, doc, rest, err := convertDoc(readmeEngine, src, o.Full, func() parser.Context {
		pc := parser.NewContext(parser.WithIDs(&ids{prefix: idPrefix, used: map[string]int{}}))
		pc.Set(keyHTMLOpts, o)
		pc.Set(keyAutolinks, o.Autolinks) // sin reglas no hace nada
		if user != nil {
			pc.Set(keyUserHTML, user)
		}
		pc.Set(keyMath, &mathState{off: o.NoMath})
		return pc
	})
	if err != nil {
		return "", err
	}
	out = strings.ReplaceAll(out, `<a href="http`, `<a rel="noopener noreferrer nofollow ugc" href="http`)
	// Aquí «<pre><code» solo lo escribe el motor para un bloque de código en markdown: un <pre> de la persona lleva atributos.
	out = strings.ReplaceAll(out, "<pre><code", "<pre"+codeClass+"><code")
	if user != nil && user.containers {
		// Después de lo anterior: el analizador ordena los atributos de <a>, y un enlace escrito a mano repetiría el rel.
		out = balance(out, len(src))
	} else if user != nil {
		out = strings.ReplaceAll(out, " "+authorMark+`=""`, "") // sin contenedores no hay quien envuelva un bloque
	}
	// Los bloques de código y las tablas anchas se desplazan en horizontal: con tabindex llegan al teclado.
	out = strings.ReplaceAll(out, "<pre><code", `<pre tabindex="0"><code`)
	out = strings.ReplaceAll(out, "<pre"+codeClass+"><code", "<pre"+codeClass+` tabindex="0"><code`)
	out = strings.ReplaceAll(out, "<table>", `<table tabindex="0">`) + rest
	return out, missed(doc)
}

// readmePage es lo que el pintor devuelve de un README o de una conversación.
type readmePage struct {
	HTML    string
	NoColor bool
	NoHTML  bool // tenía HTML escrito a mano y salió sin él (lo marca el servidor)
	Late    bool // alguna fórmula no salió por tiempo
	Slow    bool // algún bloque de código no se coloreó por tiempo
	Undrawn bool // fórmulas sin dibujar para una visita sin sesión; HTML ya lleva el aviso
}

// Degraded hace que el pintor no lo recuerde.
func (p readmePage) Degraded() bool { return p.NoColor }

// lateKept es lo que se recuerda un texto al que le faltaron fórmulas por tiempo.
const lateKept = 30 * time.Second

// Lasts hace que el pintor lo recuerde solo un rato; 0, sin plazo.
func (p readmePage) Lasts() time.Duration {
	switch {
	case p.Late:
		return lateKept
	case p.Slow:
		return highlight.SlowKept
	}
	return 0
}

// result es la página como la devuelve RenderReadme: lo degradado llega con un error que dice que no se guarde.
func (p readmePage) result() (string, error) {
	switch {
	case p.NoHTML:
		return p.HTML, errNoHTML
	case p.NoColor:
		return p.HTML, ErrNoColor
	case p.Undrawn:
		if _, later := (readmePage{Late: p.Late, Slow: p.Slow}).result(); later != nil {
			return p.HTML, errors.Join(errUndrawn, later)
		}
		return p.HTML, errUndrawn
	case p.Late:
		return p.HTML, errLate
	case p.Slow:
		return p.HTML, errSlow
	}
	return p.HTML, nil
}

func readmePageHere(src []byte, o HTMLOptions) (readmePage, error) {
	return pageOf(renderReadmeHere(src, o))
}

// pageOf es lo pintado como viaja desde el pintor: lo degradado va en la página y no como error.
func pageOf(out string, err error) (readmePage, error) {
	switch {
	case errors.Is(err, errUndrawn):
		page := readmePage{HTML: undrawnNotice + out, Undrawn: true}
		if both, ok := err.(interface{ Unwrap() []error }); ok { // faltó además algo por sitio o por tiempo (missed)
			other, _ := pageOf("", both.Unwrap()[1])
			page.NoColor, page.Late, page.Slow = other.NoColor, other.Late, other.Slow
		}
		return page, nil
	case errors.Is(err, errLate): // antes que ErrNoColor, que también lo es
		return readmePage{HTML: out, Late: true}, nil
	case errors.Is(err, errSlow):
		return readmePage{HTML: out, Slow: true}, nil
	case errors.Is(err, ErrNoColor):
		return readmePage{HTML: out, NoColor: true}, nil
	}
	return readmePage{HTML: out}, err
}
