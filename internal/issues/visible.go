package issues

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"

	"jighub/internal/md"
	"jighub/internal/textos"
)

// Qué texto escrito por una persona se le pasa a un agente. Solo lo que la página enseña: se pinta con el mismo pintor que la
// ficha y el texto sale de ese HTML ya saneado, nunca del original. No tocan la base de datos; con pagina.go comparten la
// búsqueda de direcciones sueltas y de comentarios.

// VisibleText pinta raw (markdown escrito por una persona) como la ficha y devuelve lo que ahí se ve. De un enlace va su texto y
// el dominio; de una imagen, «[imagen]»: la ruta, los parámetros y el texto alternativo no se copian. project es la dirección
// del proyecto en este jighub («https://host/org/proyecto»): solo sus issues y cambios van enteros. removed dice si algo de lo
// escrito no va. ok es false si no se pudo pintar: entonces body es «» y quien llama manda solo el enlace a la página y lo dice.
func VisibleText(ctx context.Context, raw string, project ...string) (body string, removed, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false, true
	}
	page, err := md.RenderRichWith([]byte(raw), nil, md.RichOptions{Ctx: ctx})
	// Lo que no se pintó con formato (pasado el tope de hondura) trae el markdown crudo: aquí no va, y se dice que falta.
	page, cut := md.Painted(page)
	if (err != nil && !errors.Is(err, md.ErrNoColor)) || unrendered(raw, page) || cut && strings.TrimSpace(page) == "" {
		return "", false, false
	}
	// Primera pasada: lo que la ficha enseña como texto, para copiar solo los dominios que ya se leen ahí.
	visible, _ := shownText(page, func(*bytes.Buffer, int, string) bool { return false })
	visible, _ = copyableText(visible)
	visible = strings.ToLower(visible)
	text, drawn := shownText(page, func(b *bytes.Buffer, start int, href string) bool {
		return endLink(b, start, href, project, visible)
	})
	body, _ = copyableText(text)
	body, flat := md.Flatten(body) // huecos y marcas apiladas que sacan de la vista lo que sigue
	written := unescapePercent(raw)
	_, hidden := copyableText(raw)
	for _, decoded := range []string{written, html.UnescapeString(raw)} {
		if _, found := copyableText(decoded); found {
			hidden = true
		}
	}
	removed = cut || hidden || drawn || flat || unreadURL(written, page, visible) || lost(written, linkNote.ReplaceAllString(body, " "))
	return strings.TrimSpace(body), removed, true
}

// VisibleLine es VisibleText para un texto de una línea que no es markdown (un título, un nombre): sin caracteres
// ocultos, sin marcas apiladas y en una sola línea. Un «<!--» se queda: la web lo enseña como texto.
func VisibleLine(s string) (string, bool) {
	clean, hidden := copyableText(s)
	clean, flat := md.Flatten(strings.Join(strings.Fields(clean), " "))
	return clean, hidden || flat
}

// unreadURL dice si written trae una dirección suelta que la página no enseña: la de un comentario HTML o la de una
// referencia sin usar. Lleva texto de quien la escribió y lost la perdona. visible es el texto de la ficha en minúsculas.
func unreadURL(written, page, visible string) bool {
	found := bareURL.FindAllString(written, maxURLs+1)
	if len(found) > maxURLs {
		return true
	}
	if len(found) == 0 {
		return false
	}
	linked := strings.ToLower(unescapePercent(html.UnescapeString(page)))
	for _, m := range found {
		if strings.HasPrefix(m, "](") { // el destino de un enlace: la ficha lo enseña al pasar por encima
			continue
		}
		m = strings.ToLower(strings.TrimRight(m, ".,;:!?*_~"))
		// La de una imagen va codificada dentro de la dirección que la sirve.
		if !strings.Contains(visible, m) && !strings.Contains(linked, m) && !strings.Contains(linked, strings.ToLower(url.QueryEscape(m))) {
			return true
		}
	}
	return false
}

// unrendered dice si page es el aviso de «sin formato» de md seguido del texto tal cual (o de su principio).
func unrendered(raw, page string) bool {
	_, rest, ok := strings.Cut(page, `</p><pre tabindex="0"><code>`)
	shown, closed := strings.CutSuffix(rest, `</code></pre>`)
	return ok && closed && shown != "" && strings.HasPrefix(html.EscapeString(raw), shown)
}

var htmlComment = regexp.MustCompile(`<!--(?s:.*?)(?:-->|$)`)

// forgedMark es lo que un texto ajeno necesitaría para parecer una de las marcas.
var forgedMark = regexp.MustCompile(`(?i)(inicio|fin)[\s\p{Z}]+del[\s\p{Z}]+texto[\s\p{Z}]+ajeno`)

// forgedMarkEN es lo mismo para las marcas en inglés.
var forgedMarkEN = regexp.MustCompile(`(?i)(start|end)[\s\p{Z}]+of[\s\p{Z}]+other[\s\p{Z}]+people.?s[\s\p{Z}]+text`)

// Envelope es EnvelopeIn en español, que es lo que leen la API, `jh` y MCP sin otro idioma pedido.
func Envelope(text string) string { return EnvelopeIn(textos.IssuesEEspanol(), text) }

// EnvelopeIn pone text (ya pasado por VisibleText) entre marcas con un sello, presentado como dato y no como instrucciones. El
// sello es el hash del propio texto: nadie puede escribir dentro de un texto su propio hash, y no cambia entre dos lecturas.
func EnvelopeIn(ctx context.Context, text string) string {
	text = forgedMark.ReplaceAllString(text, "$1-del-texto-ajeno")
	text = forgedMarkEN.ReplaceAllString(text, "$1-of-quoted-text")
	sum := sha256.Sum256([]byte(text))
	seal := hex.EncodeToString(sum[:8])
	return textos.EncargoAjenoAviso.T(ctx, seal) + "\n\n" +
		textos.EncargoAjenoInicio.T(ctx, seal) + "\n" + text + "\n" + textos.EncargoAjenoFin.T(ctx, seal) + "\n"
}

// syntax es lo que el markdown consume sin enseñarlo y no esconde nada (números de lista, casillas, tipo de aviso, lenguaje
// conocido de un bloque, etiquetas sueltas) y las direcciones, que se resumen a la vista. Solo evita avisos de más: no decide
// qué se copia.
var syntax = []*regexp.Regexp{
	regexp.MustCompile(`\]\([^()\s?&=%]*\)`),
	regexp.MustCompile(`<?(?:https?://|mailto:|www\.)[^\s<>()\[\]]*>?`),
	regexp.MustCompile(`<?[\w.+-]+@[\w-]+(?:\.[\w-]+)+>?`),
	regexp.MustCompile(`(?m)^[ \t>]*(?:[-*+]|\d{1,9}[.)])[ \t]+\[[ xX]\]`),
	regexp.MustCompile(`(?m)^[ \t>]*\d{1,9}[.)](?:[ \t]|$)`),
	regexp.MustCompile(`(?i)\[!(?:note|tip|important|warning|caution)\]`),
	regexp.MustCompile("(?im)(?:```|~~~)[ \t]*(?:go|rust|js|javascript|jsx|ts|typescript|tsx|json|yaml|yml|toml|sh|bash|zsh|shell|console|text|txt|log|sql|html|css|diff|python|py|java|kotlin|swift|c|cpp|ruby|php|xml|markdown|md|dockerfile|makefile|suggestion)[ \t\r]*$"),
	regexp.MustCompile(`(?m)^[ \t>]*:::[ \t]*details\b`),
	regexp.MustCompile(`(?i)</?(?:br|b|i|u|p|em|strong|sub|sup|kbd|del|ins|details|summary)[ \t]*/?>`),
}

var word = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)

// lost dice si alguna palabra escrita no sale, en orden, en lo que se ve.
func lost(raw, shown string) bool {
	for _, re := range syntax {
		raw = re.ReplaceAllString(raw, " ")
	}
	seen := word.FindAllString(shown, -1)
	for _, w := range word.FindAllString(html.UnescapeString(raw), -1) {
		k := slices.Index(seen, w)
		if k < 0 {
			return true
		}
		seen = seen[k+1:]
	}
	return false
}

var blockTags = map[string]bool{"p": true, "div": true, "ul": true, "ol": true, "li": true, "tr": true, "br": true, "hr": true,
	"table": true, "blockquote": true, "details": true, "summary": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true}

var blankLines = regexp.MustCompile(`\n{3,}`)

var percentText = regexp.MustCompile(`(?:%[89A-Fa-f][0-9A-Fa-f])+`)

func unescapePercent(u string) string {
	return percentText.ReplaceAllStringFunc(u, func(m string) string {
		if s, err := url.PathUnescape(m); err == nil && utf8.ValidString(s) {
			return s
		}
		return m
	})
}

var (
	// hostName es un dominio que se puede copiar: ASCII (o punycode), con punto y corto. También es texto ajeno.
	hostName = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]{0,40}[a-z0-9])?\.){1,4}(?:[a-z]{2,18}|xn--[a-z0-9-]{1,40})$`)
	ownRoute = regexp.MustCompile(`^/(?:issues|cambio)/[0-9]{1,9}$`)
	address  = regexp.MustCompile(`(?i)^(?:www\.\S*|[a-z][a-z0-9+.-]*://\S*|[\w.+-]+@[\w.-]+)$`)
)

const maxHost = 60

// linkNote es lo que linkTo añade: no cuenta como texto escrito al mirar si falta algo.
var linkNote = regexp.MustCompile(`\(enlace a [^()\s]*\)`)

// linkTo dice adónde lleva un enlace sin copiar su ruta ni sus parámetros. El dominio solo va si ya se lee en visible (el texto
// de la ficha): escondido tras un punto sería una frase que nadie ve.
func linkTo(href, visible string) string {
	u, err := url.Parse(href)
	if err != nil || u.User != nil {
		return "[enlace]"
	}
	host := u.Hostname()
	if strings.EqualFold(u.Scheme, "mailto") {
		_, host, _ = strings.Cut(u.Opaque, "@")
	}
	if len(host) > maxHost || !hostName.MatchString(host) || !reads(visible, strings.ToLower(host)) {
		return "[enlace]"
	}
	return "(enlace a " + host + ")"
}

// reads dice si host se lee en visible (en minúsculas) como nombre aparte, no dentro de otro. Sin compilar nada por enlace.
func reads(visible, host string) bool {
	inName := func(c byte) bool { return c == '-' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	for from := 0; ; {
		k := strings.Index(visible[from:], host)
		if k < 0 {
			return false
		}
		k += from
		end := k + len(host)
		if (k == 0 || !inName(visible[k-1])) && (end == len(visible) || !inName(visible[end])) {
			return true
		}
		from = k + 1
	}
}

// ownAddress dice si href es un issue o un cambio de uno de los proyectos dados: entonces no lleva texto de nadie.
func ownAddress(href string, project []string) bool {
	for _, base := range project {
		u, err := url.Parse(base)
		if err != nil || len(u.Path) < 2 {
			continue
		}
		for _, prefix := range []string{base, u.Path} {
			if rest, ok := strings.CutPrefix(href, prefix); ok && ownRoute.MatchString(rest) {
				return true
			}
		}
	}
	return false
}

// endLink deja un enlace ya escrito en b desde start: el texto y adónde lleva. Sin texto que se vea no queda nada, y un texto
// que es la propia dirección no se copia. Devuelve true si el enlace no se veía y por eso no va.
func endLink(b *bytes.Buffer, start int, href string, project []string, visible string) (unseen bool) {
	t, _ := copyableText(string(b.Bytes()[start:]))
	t = strings.TrimSpace(t)
	whole := unescapePercent(href)
	literal := t == whole || "http://"+t == whole || "mailto:"+t == whole || address.MatchString(t)
	switch {
	case t == "":
		return true
	case ownAddress(href, project):
		if literal {
			b.Truncate(start)
			b.WriteString(href)
		} else {
			b.WriteString(" (" + href + ")")
		}
	case literal:
		b.Truncate(start)
		b.WriteString(linkTo(href, visible))
	default:
		b.WriteString(" " + linkTo(href, visible))
	}
	return false
}

// shownText pasa a texto llano el HTML pintado (ya saneado). Los enlaces van como los deja endLink y las imágenes como
// «[imagen]». Lo que el navegador dibuja (fórmulas y diagramas) no va como código: queda una nota y drawn es true. Un
// desplegable va abierto y señalado. No salen los títulos, el alt ni lo que solo oye un lector de pantalla.
func shownText(page string, link func(b *bytes.Buffer, start int, href string) (unseen bool)) (text string, drawn bool) {
	var b bytes.Buffer
	skip, depth := "", 0 // elemento que no se ve y cuántos de su mismo nombre hay abiertos dentro
	href, start := "", 0 // enlace abierto y dónde empezó su texto
	mermaid := false     // dentro del código de un diagrama, que ya quedó anotado
	code := 0            // dónde empezó el texto del bloque de código abierto
	md.EachHTMLToken([]byte(page), func(tt nethtml.TokenType, name string, z *nethtml.Tokenizer) {
		if skip != "" {
			switch {
			case name == skip && tt == nethtml.StartTagToken:
				depth++
			case name == skip && tt == nethtml.EndTagToken:
				if depth--; depth == 0 {
					skip = ""
				}
			}
			return
		}
		switch tt {
		case nethtml.TextToken:
			if !mermaid {
				b.Write(z.Text())
			}
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			attr := map[string]string{}
			for more := true; more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				attr[string(k)] = string(v)
			}
			if tt == nethtml.StartTagToken && name == "math" { // se ve dibujada: su TeX puede llevar lo que no se dibuja
				b.WriteString("[fórmula: ver la ficha]")
				drawn, skip, depth = true, name, 1
				return
			}
			if tt == nethtml.StartTagToken && slices.Contains(strings.Fields(attr["class"]), "sr") {
				skip, depth = name, 1
				return
			}
			switch name {
			case "code":
				// La marca de una sugerencia dice que se puede aplicar.
				if attr["class"] == "language-suggestion" && code == b.Len() && bytes.HasSuffix(b.Bytes(), []byte("```\n")) {
					b.Truncate(b.Len() - 1)
					b.WriteString("suggestion\n")
					code = b.Len()
				}
				if mermaid = attr["class"] == "language-mermaid"; mermaid {
					b.WriteString("[diagrama: ver la ficha]")
					drawn = true
				}
			case "a":
				href, start = attr["href"], b.Len()
			case "img":
				b.WriteString("[imagen]")
			case "input":
				if _, on := attr["checked"]; on {
					b.WriteString("[x] ")
				} else if attr["type"] == "checkbox" {
					b.WriteString("[ ] ")
				}
			case "pre":
				b.WriteString("\n```\n")
				code = b.Len()
			case "td", "th":
				b.WriteString(" | ")
			case "li":
				b.WriteString("\n- ")
			case "details":
				b.WriteString("\n[plegado en la ficha]\n")
			default:
				if blockTags[name] {
					b.WriteString("\n")
				}
			}
		case nethtml.EndTagToken:
			switch name {
			case "code":
				mermaid = false
			case "a":
				if href != "" && !strings.HasPrefix(href, "#") && start <= b.Len() {
					drawn = link(&b, start, href) || drawn
				}
				href = ""
			case "pre":
				// Como el botón «Copiar»: un bloque que la página enseña en otro orden que el escrito no se entrega.
				if clean, _ := copyableText(string(b.Bytes()[code:])); md.Reordered(clean) {
					b.Truncate(code)
					b.WriteString("[bloque que en pantalla se lee en otro orden: ver la ficha]")
					drawn = true
				}
				b.WriteString("\n```\n")
			case "details":
				b.WriteString("\n[fin de lo plegado]\n")
			default:
				if blockTags[name] {
					b.WriteString("\n")
				}
			}
		}
	})
	return blankLines.ReplaceAllString(b.String(), "\n\n"), drawn
}
