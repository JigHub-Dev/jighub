package conv

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// ErrNoText: quien mira no puede leer el texto de ese comentario.
var ErrNoText = idioma.NuevoError(textos.IssuesDConvSinTexto)

// ReadsText es la única regla de quién lee el texto de un comentario (las versiones anteriores piden además ReadsVersions):
//   - pendiente de una revisión sin enviar: solo su autor;
//   - oculto por moderación, borrado o no: solo quien modera;
//   - borrado: su autor y quien modera;
//   - el resto: quien ve el proyecto (eso lo decide la capa web).
func ReadsText(c store.ConvComment, hidden bool, v Viewer) bool {
	mine := c.AuthorID != nil && v.UserID != nil && *c.AuthorID == *v.UserID
	switch {
	case c.PendingBy != nil:
		return v.UserID != nil && *c.PendingBy == *v.UserID
	case hidden:
		return v.Moderator
	case c.DeletedAt.Valid:
		return mine || v.Moderator
	}
	return true
}

// ReadsVersions es quién lee las versiones anteriores de un texto. writer es quien lo escribió: el autor del comentario o,
// en una descripción, quien abrió el issue, la discusión o la propuesta.
//   - oculto, borrado o pendiente: manda ReadsText, que ya es más estricta;
//   - editado y a la vista: quien lo escribió y quienes tienen un rol en el proyecto (poder leer un proyecto público no
//     basta). Los demás solo saben que se editó y cuándo.
func ReadsVersions(c store.ConvComment, hidden bool, v Viewer, writer *uuid.UUID) bool {
	if !ReadsText(c, hidden, v) {
		return false
	}
	if hidden || c.DeletedAt.Valid || c.PendingBy != nil {
		return true
	}
	mine := writer != nil && v.UserID != nil && *writer == *v.UserID
	return mine || v.HasRole || v.Moderator
}
