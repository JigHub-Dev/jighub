package web

import (
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Acciones de un comentario o una descripción (docs/CONVERSACION.md, «Citar y abrir un issue»): su texto como cita para la
// respuesta y un issue nuevo que parte de él.

// maxCited es lo que se cita de un texto: deja sitio para la respuesta dentro del tope de un comentario.
const maxCited = 30000

// suggestionFence es la apertura de un bloque ```suggestion, también dentro de una cita.
var suggestionFence = regexp.MustCompile("(?m)^([ \t>]*(?:```+|~~~+))[ \t]*suggestion\\b")

var citedHandle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{1,38}$`)

// citedMarkdown pone body como cita. Una sugerencia citada queda como código corriente: si no, la respuesta la ofrecería
// para aplicar.
func citedMarkdown(body string) string {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	body = suggestionFence.ReplaceAllString(body, "$1")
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

// citable es el comentario idText si quien mira puede repetir su texto: de este proyecto y a la vista (ni borrado, ni
// oculto, ni un pendiente sin enviar).
func (s *Server) citable(r *http.Request, ref ProjectRef, idText string) (store.ConvComment, bool) {
	id, err := uuid.Parse(idText)
	if err != nil {
		return store.ConvComment{}, false
	}
	c, err := s.conv.Comment(r.Context(), id)
	if err != nil || c.ProjectID != ref.Project.ID || c.DeletedAt.Valid || c.PendingBy != nil || strings.TrimSpace(c.Body) == "" {
		return store.ConvComment{}, false
	}
	switch c.SubjectKind {
	case "land", "issue", "proposal", "discussion":
	default:
		return store.ConvComment{}, false
	}
	// Lo oculto no se repite, tampoco por quien modera: citarlo lo volvería a publicar.
	if hidden, err := s.conv.IsHidden(r.Context(), c.ID); err != nil || hidden || s.discussionWithheld(r, ref, c) {
		return store.ConvComment{}, false
	}
	return c, true
}

// commentCite da la cita de un comentario en texto, para «Citar en la respuesta» sin nada seleccionado.
func (s *Server) commentCite(w http.ResponseWriter, r *http.Request, ref ProjectRef, _ *store.User) {
	c, ok := s.citable(r, ref, r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, citedMarkdown(c.Body))
}

// issueFromComment es el cuerpo de un issue que parte de un comentario: la cita y de dónde salió.
func (s *Server) issueFromComment(r *http.Request, ref ProjectRef, idText string) (string, bool) {
	c, ok := s.citable(r, ref, idText)
	if !ok {
		return "", false
	}
	k, ok := s.conv.KindOf(c.SubjectKind)
	if !ok {
		return "", false
	}
	// La numeración de las discusiones es aparte: «#3» ahí enlazaría el issue 3.
	where := "una discusión"
	switch c.SubjectKind {
	case "land":
		where = "@" + c.SubjectKey
	case "issue", "proposal":
		where = "#" + c.SubjectKey
	}
	href := ref.Base() + k.Path(c.SubjectKey)
	var origin string
	if c.Role == "description" {
		href += "#descripcion"
		origin = "Sale de la descripción de " + where
	} else {
		href += "#c-" + c.ID.String()
		who := c.AuthorName
		if citedHandle.MatchString(who) {
			who = "@" + who
		}
		origin = "Sale de un comentario de " + who + " en " + where
	}
	return citedMarkdown(c.Body) + "\n" + origin + " ([ver el original](" + href + ")).\n", true
}

// citableView dice si un texto ya pintado se puede citar.
func citableView(c conv.Comment) bool {
	return c.ID != uuid.Nil && c.Raw != "" && !c.Deleted && !c.Pending && c.Hidden == nil
}
