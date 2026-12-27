package review

// Qué notas de jig son la copia de una revisión de jighub: lo usan la página de un cambio y «¿por qué esto es así?».

import (
	"slices"
	"strings"

	"github.com/google/uuid"
)

// LinkedReview es la revisión que enlaza el texto de una nota («…#rev-<id>»).
func LinkedReview(text string) (uuid.UUID, bool) {
	i := strings.LastIndex(text, "#rev-")
	if i < 0 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(text[i+len("#rev-"):])
	return id, err == nil
}

// NoteIsCopy dice si la nota de jig (id, quién la firma, texto y si se cerró allí) es la copia de una de reviews, que se
// enseña como revisión. La de un reparo que alguien cerró en jig y aquí sigue abierto no se esconde. Al revés no se mira: la
// ficha guardada puede ser anterior al cierre.
func NoteIsCopy(id, by, text string, resolved bool, reviews []Item) bool {
	i := slices.IndexFunc(reviews, func(r Item) bool { return r.JigNoteID != "" && r.JigNoteID == id })
	if i < 0 { // al reenlazar con jig se olvidan los ids: su nota se reconoce por el enlace y por quién la firma
		i = slices.IndexFunc(reviews, func(r Item) bool { return r.Reviewer == by && strings.HasSuffix(text, "#rev-"+r.ID.String()) })
	}
	return i >= 0 && !(resolved && reviews[i].Open)
}
