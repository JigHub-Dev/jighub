package md

import (
	"bytes"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// emojis es la tabla corta y fija de `:nombre:` que se reconoce (los más comunes de GitHub), con el nombre que lee un
// lector de pantalla.
var emojis = map[string][2]string{
	"tada": {"🎉", "celebración"}, "rocket": {"🚀", "cohete"}, "sparkles": {"✨", "destellos"}, "fire": {"🔥", "fuego"}, // idioma: no: se traduce al pintar (EnIdioma)
	"bug": {"🐛", "bicho"}, "white_check_mark": {"✅", "hecho"}, "heavy_check_mark": {"✔️", "marca de verificación"}, // idioma: no: se traduce al pintar (EnIdioma)
	"x": {"❌", "error"}, "warning": {"⚠️", "aviso"}, "eyes": {"👀", "ojos"}, "+1": {"👍", "me gusta"}, "thumbsup": {"👍", "me gusta"}, // idioma: no: se traduce al pintar (EnIdioma)
	"-1": {"👎", "no me gusta"}, "thumbsdown": {"👎", "no me gusta"}, "heart": {"❤️", "corazón"}, "memo": {"📝", "nota"}, // idioma: no: se traduce al pintar (EnIdioma)
	"bulb": {"💡", "idea"}, "construction": {"🚧", "en obras"}, "lock": {"🔒", "candado"}, "zap": {"⚡", "rayo"}, // idioma: no: se traduce al pintar (EnIdioma)
	"boom": {"💥", "explosión"}, "hammer": {"🔨", "martillo"}, "wrench": {"🔧", "llave"}, "package": {"📦", "paquete"}, // idioma: no: se traduce al pintar (EnIdioma)
	"books": {"📚", "libros"}, "question": {"❓", "pregunta"}, "point_right": {"👉", "señalando"}, "pray": {"🙏", "gracias"}, // idioma: no: se traduce al pintar (EnIdioma)
	"clap": {"👏", "aplauso"}, "thinking": {"🤔", "pensando"}, "smile": {"😄", "sonrisa"}, "wink": {"😉", "guiño"}, // idioma: no: se traduce al pintar (EnIdioma)
	"sweat_smile": {"😅", "alivio"}, "cry": {"😢", "llanto"}, "100": {"💯", "cien"}, "rotating_light": {"🚨", "alarma"}, // idioma: no: se traduce al pintar (EnIdioma)
	"recycle": {"♻️", "reciclar"}, "wastebasket": {"🗑️", "papelera"}, "mag": {"🔍", "lupa"}, "link": {"🔗", "enlace"}, // idioma: no: se traduce al pintar (EnIdioma)
	"star": {"⭐", "estrella"}, "muscle": {"💪", "fuerza"}, "handshake": {"🤝", "acuerdo"}, "broom": {"🧹", "escoba"}, // idioma: no: se traduce al pintar (EnIdioma)
	"robot": {"🤖", "robot"}, "art": {"🎨", "paleta"}, "snail": {"🐌", "caracol"}, "turtle": {"🐢", "tortuga"}, // idioma: no: se traduce al pintar (EnIdioma)
	"partying_face": {"🥳", "celebración"}, "slightly_smiling_face": {"🙂", "sonrisa"}, "relaxed": {"☺️", "sonrisa"}, "smiley": {"😃", "sonrisa"}, // idioma: no: se traduce al pintar (EnIdioma)
	"grinning": {"😀", "sonrisa"}, "blush": {"😊", "sonrisa"}, "sunglasses": {"😎", "sonrisa"}, "laughing": {"😆", "risa"}, "joy": {"😂", "risa"}, // idioma: no: se traduce al pintar (EnIdioma)
	"sob": {"😭", "llanto"}, "shrug": {"🤷", "ni idea"}, "man_shrugging": {"🤷‍♂️", "ni idea"}, "woman_shrugging": {"🤷‍♀️", "ni idea"}, // idioma: no: se traduce al pintar (EnIdioma)
	"pencil2": {"✏️", "lápiz"}, "computer": {"💻", "computadora"}, "cloud": {"☁️", "nube"}, "floppy_disk": {"💾", "disquete"}, "coffee": {"☕", "café"}, // idioma: no: se traduce al pintar (EnIdioma)
	"gear": {"⚙️", "engranaje"}, "book": {"📖", "libro"}, "point_down": {"👇", "señalando"}, "arrow_right": {"➡️", "flecha"}, "globe_with_meridians": {"🌐", "globo terráqueo"}, // idioma: no: se traduce al pintar (EnIdioma)
}

var kindEmoji = ast.NewNodeKind("JighubEmoji")

type emojiNode struct {
	ast.BaseInline
	glyph, label string
}

func (n *emojiNode) Kind() ast.NodeKind         { return kindEmoji }
func (n *emojiNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

func isEmojiChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '-'
}

type span struct {
	from, to int
	node     ast.Node
}

// scanEmoji encuentra los `:nombre:` conocidos de un texto. No toca horas («10:30:15») ni nada pegado a una palabra.
func scanEmoji(s string) []span {
	var out []span
	for i := 0; i < len(s); i++ {
		if s[i] != ':' || (i > 0 && (isWord(s[i-1]) || s[i-1] == ':')) {
			continue
		}
		j := i + 1
		for j < len(s) && isEmojiChar(s[j]) {
			j++
		}
		if j == i+1 || j >= len(s) || s[j] != ':' || (j+1 < len(s) && isWord(s[j+1])) {
			continue
		}
		e, ok := emojis[s[i+1:j]]
		if !ok {
			continue
		}
		out = append(out, span{from: i, to: j + 1, node: &emojiNode{glyph: e[0], label: e[1]}})
		i = j
	}
	return out
}

type emojiTransformer struct{}

func (emojiTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var texts []*ast.Text
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink, ast.KindImage, ast.KindCodeSpan:
			return ast.WalkSkipChildren, nil
		case ast.KindText:
			texts = append(texts, n.(*ast.Text))
		}
		return ast.WalkContinue, nil
	})
	for _, t := range texts {
		if t.Parent() == nil { // ya se juntó con el anterior
			continue
		}
		joinSplit(t, src)
		if hits := scanEmoji(string(t.Segment.Value(src))); len(hits) > 0 {
			replaceText(t, hits)
		}
	}
}

// joinSplit junta a t los trozos seguidos que goldmark dejó aparte: cada `_` suelto corta el texto, y partiría
// `:sweat_smile:`.
func joinSplit(t *ast.Text, src []byte) {
	if t.SoftLineBreak() || t.HardLineBreak() || bytes.IndexByte(t.Segment.Value(src), ':') < 0 {
		return
	}
	for {
		next, ok := t.NextSibling().(*ast.Text)
		if !ok || !t.Merge(next, src) {
			return
		}
		t.Parent().RemoveChild(t.Parent(), next)
		if t.SoftLineBreak() || t.HardLineBreak() {
			return
		}
	}
}

// replaceText cambia los tramos dados de un nodo de texto por otros nodos, conservando el texto de en medio y el salto
// de línea que cerraba el segmento.
func replaceText(t *ast.Text, spans []span) {
	seg := t.Segment
	parent := t.Parent()
	after := ast.Node(t)
	prev := 0
	cut := func(a, b int) {
		if b > a {
			nt := ast.NewTextSegment(text.NewSegment(seg.Start+a, seg.Start+b))
			parent.InsertAfter(parent, after, nt)
			after = nt
		}
	}
	for _, h := range spans {
		cut(prev, h.from)
		parent.InsertAfter(parent, after, h.node)
		after = h.node
		prev = h.to
	}
	cut(prev, seg.Len())
	soft, hard := t.SoftLineBreak(), t.HardLineBreak()
	parent.RemoveChild(parent, t)
	if last, ok := after.(*ast.Text); ok {
		last.SetSoftLineBreak(soft)
		last.SetHardLineBreak(hard)
	} else if soft || hard {
		nt := ast.NewTextSegment(text.NewSegment(seg.Stop, seg.Stop))
		nt.SetSoftLineBreak(soft)
		nt.SetHardLineBreak(hard)
		parent.InsertAfter(parent, after, nt)
	}
}

func renderEmoji(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		e := n.(*emojiNode)
		_, _ = w.WriteString(`<span class="emoji" role="img" aria-label="` + escAttr(e.label) + `">` + e.glyph + `</span>`)
	}
	return ast.WalkContinue, nil
}
