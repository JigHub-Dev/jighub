package md

// Enlaces de la wiki del proyecto (docs/diseno/WIKI.md): `[[Título]]`, `[[Título|texto]]` y direcciones relativas. Solo actúan
// cuando el render trae RichOptions.Wiki; en la conversación `[[…]]` sigue siendo texto.

import (
	"bytes"
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// WikiLinks es lo que el render necesita saber de la wiki en la que está el texto. Viaja al proceso pintor y forma parte de
// la clave de su caché: Slugs va ordenado.
type WikiLinks struct {
	Base  string   // ruta de la wiki, por ejemplo /equipo/proyecto/wiki
	Slugs []string // direcciones que llevan a una página (actuales y viejas), ordenadas
	New   bool     // quien mira puede crear páginas: un enlace a la que falta lleva a escribirla
	// Missing es lo que dice el enlace a una página que no existe, en el idioma de quien mira; vacío, en español.
	Missing string
}

// wikiSlugMax acota la dirección de una página; wikiTargetMax, lo que puede ir entre corchetes.
const (
	wikiSlugMax   = 80
	wikiTargetMax = 300
)

// WikiSlug es la dirección que le corresponde a un título: minúsculas sin acentos, guiones entre palabras y hasta 80
// caracteres. Vacía si del título no sale ninguna (o sale «nueva», que es la pantalla de crear).
func WikiSlug(title string) string {
	folded, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), strings.ToLower(title))
	if err != nil {
		return ""
	}
	var b strings.Builder
	dash := false
	for _, r := range folded {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= wikiSlugMax {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "nueva" {
		return ""
	}
	return out
}

func wikiOf(pc parser.Context) *WikiLinks {
	st, _ := pc.Get(keyOpts).(*richState)
	if st == nil {
		return nil
	}
	return st.Wiki
}

// wikiParser lee `[[Título]]` antes de que el analizador de enlaces vea el primer corchete.
type wikiParser struct{}

func (wikiParser) Trigger() []byte { return []byte{'['} }

func (wikiParser) Parse(_ ast.Node, block text.Reader, pc parser.Context) ast.Node {
	w := wikiOf(pc)
	if w == nil {
		return nil
	}
	line, seg := block.PeekLine()
	if len(line) < 5 || line[0] != '[' || line[1] != '[' {
		return nil
	}
	end := bytes.Index(line[2:min(len(line), wikiTargetMax+4)], []byte("]]"))
	if end <= 0 {
		return nil
	}
	inner := line[2 : 2+end]
	if bytes.ContainsAny(inner, "[]\n") {
		return nil
	}
	target, from := inner, 0
	label := inner
	if i := bytes.IndexByte(inner, '|'); i >= 0 {
		target, label, from = inner[:i], inner[i+1:], i+1
	}
	slug := WikiSlug(string(target))
	lead := len(label) - len(bytes.TrimLeft(label, " \t"))
	label = bytes.TrimSpace(label)
	if slug == "" || len(label) == 0 {
		return nil
	}
	start := seg.Start + 2 + from + lead
	block.Advance(end + 4)

	link := ast.NewLink()
	if _, ok := slices.BinarySearch(w.Slugs, slug); ok || !w.New {
		link.Destination = []byte(w.Base + "/" + slug)
	} else {
		link.Destination = []byte(w.Base + "/nueva?titulo=" + url.QueryEscape(strings.TrimSpace(string(target))))
	}
	if _, ok := slices.BinarySearch(w.Slugs, slug); !ok {
		link.SetAttributeString("class", []byte("wiki-falta"))
		link.SetAttributeString("title", []byte(cmp.Or(w.Missing, textos.IssuesDWikiNoExiste.En(idioma.ES))))
	}
	link.AppendChild(link, ast.NewTextSegment(text.NewSegment(start, start+len(label))))
	return link
}

// wikiRelative es lo que en una página de la wiki se resuelve contra la wiki: otra página o una imagen subida.
var wikiRelative = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*(#[^\s]*)?|-/imagen/[0-9a-f-]{36})$`)

// wikiTransformer hace absolutas las direcciones relativas, para que valgan igual en la página, en una versión vieja y en la
// vista previa, y da id a los encabezados (como en un README) para que `#sección` y `otra-pagina#sección` lleguen.
type wikiTransformer struct{}

func (wikiTransformer) Transform(doc *ast.Document, src text.Reader, pc parser.Context) {
	w := wikiOf(pc)
	if w == nil {
		return
	}
	abs := func(d []byte) []byte {
		if !wikiRelative.Match(d) {
			return d
		}
		return []byte(w.Base + "/" + string(d))
	}
	anchors := &ids{prefix: idPrefix, used: map[string]int{}}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch x := n.(type) {
		case *ast.Heading:
			if l := x.Lines(); l.Len() > 0 {
				last := l.At(l.Len() - 1)
				x.SetAttributeString("id", anchors.Generate(last.Value(src.Source()), ast.KindHeading))
			}
		case *ast.Link:
			x.Destination = abs(x.Destination)
		case *ast.Image:
			x.Destination = abs(x.Destination)
		}
		return ast.WalkContinue, nil
	})
	tocTransformer{}.Transform(doc, src, pc) // después, con los encabezados ya con su id
}
