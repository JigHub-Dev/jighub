package conv

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// Un texto como cita y el cuerpo de un issue que parte de él (docs/CONVERSACION.md, «Citar y abrir un issue»): lo usan la
// web y la API. Quien llama comprueba antes que quien pide puede repetir ese texto.

// maxCited es lo que se cita de un texto: deja sitio para la respuesta dentro del tope de un comentario.
const maxCited = 30000

// SuggestionFence es la apertura de un bloque ```suggestion, también dentro de una cita.
var SuggestionFence = regexp.MustCompile("(?m)^([ \t>]*(?:```+|~~~+))[ \t]*suggestion\\b")

var citedHandle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{1,38}$`)

// CitedMarkdown pone body como cita. Una sugerencia citada queda como código corriente: si no, la respuesta la ofrecería
// para aplicar.
func CitedMarkdown(body string) string {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	body = SuggestionFence.ReplaceAllString(body, "$1")
	cut := len(body) > maxCited
	if cut {
		body = strings.ToValidUTF8(body[:maxCited], "")
	}
	var b strings.Builder
	for _, l := range strings.Split(body, "\n") {
		if l == "" {
			b.WriteString(">\n")
		} else {
			b.WriteString("> " + l + "\n")
		}
	}
	if cut {
		b.WriteString("> …\n")
	}
	return b.String()
}

// IssueQuote es el cuerpo de un issue que parte de c: la cita y de dónde salió, en el idioma de quien lo abre. base es
// «/organización/proyecto»; falso si de ese tipo de conversación no se puede.
func (s *Service) IssueQuote(ctx context.Context, c store.ConvComment, base string) (string, bool) {
	k, ok := s.KindOf(c.SubjectKind)
	if !ok {
		return "", false
	}
	// La numeración de las discusiones es aparte: «#3» ahí enlazaría el issue 3.
	where := textos.IssuesDConvCitaDiscusion.T(ctx)
	switch c.SubjectKind {
	case "land":
		where = "@" + c.SubjectKey
	case "issue", "proposal":
		where = "#" + c.SubjectKey
	}
	href := base + k.Path(c.SubjectKey)
	var origin string
	if c.Role == "description" {
		href += "#descripcion"
		origin = textos.IssuesDConvCitaDescripcion.T(ctx, where)
	} else {
		href += "#c-" + c.ID.String()
		who := c.AuthorName
		if citedHandle.MatchString(who) {
			who = "@" + who
		}
		origin = textos.IssuesDConvCitaComentario.T(ctx, who, where)
	}
	return CitedMarkdown(c.Body) + "\n" + origin + " ([" + textos.IssuesDConvCitaOriginal.T(ctx) + "](" + href + ")).\n" + anchorLink(ctx, c, base), true
}

var linkText = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "<", `\<`, "*", `\*`, "_", `\_`, "`", "\\`")

// anchorLink es el enlace permanente a las líneas que comentaba un comentario del diff de un cambio, para que el issue lleve
// el código (y salga bajo el archivo). Vacío si el comentario no es de líneas del archivo tal como quedó en ese @N.
func anchorLink(ctx context.Context, c store.ConvComment, base string) string {
	if c.SubjectKind != "land" || c.AnchorPath == nil || c.AnchorTx == nil || c.AnchorLine == nil || c.AnchorSide == nil ||
		*c.AnchorSide != "new" || *c.AnchorTx <= 0 || *c.AnchorLine <= 0 {
		return ""
	}
	path := *c.AnchorPath
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "ipynb", "csv", "tsv": // ahí se comenta una celda o una fila, no una línea
		return ""
	}
	from, to := int(*c.AnchorLine), int(*c.AnchorLine)
	if c.AnchorStart != nil && *c.AnchorStart > 0 {
		from = min(int(*c.AnchorStart), to)
	}
	at := "@" + strconv.FormatInt(*c.AnchorTx, 10)
	frag, label := "#L"+strconv.Itoa(from), textos.IssuesDConvCitaLinea.T(ctx, from, at)
	if to > from {
		frag, label = frag+"-L"+strconv.Itoa(to), textos.IssuesDConvCitaLineas.T(ctx, from, to, at)
	}
	dest := strings.NewReplacer("(", "%28", ")", "%29").Replace((&url.URL{Path: path}).EscapedPath())
	return "\n" + textos.IssuesDConvCitaCodigo.T(ctx) + ": [" + linkText.Replace(path) + ", " + label + "](" + base + "/archivo/" + at + "/" + dest + frag + ")\n"
}
