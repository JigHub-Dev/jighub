package vtrabajo

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// ReplyRow es una respuesta guardada en la pantalla.
type ReplyRow struct {
	ID      string
	Title   string
	Body    string
	Preview string // la primera línea, recortada
	Chars   int
}

// RepliesVM es Ajustes → Respuestas. Title y Body devuelven lo escrito cuando el formulario nuevo falló, para no perderlo.
type RepliesVM struct {
	vbase.Page
	Rows      []ReplyRow
	Max       int
	MaxTitle  int
	MaxBody   int
	Full      bool
	NewTitle  string
	NewBody   string
	NewError  string
	EditError map[string]string // id de la respuesta -> motivo del último intento fallido
}

// RepliesPickerVM es el fragmento del selector del cuadro de comentario: lo de la persona y, al comentar en un proyecto, sus
// plantillas y las de su organización, con las variables puestas.
type RepliesPickerVM struct {
	Rows         []ReplyRow
	Project, Org []ReplyRow
	// ProjectHref y OrgHref son dónde se ven y administran; vacíos si no hay nada que enseñar ahí.
	ProjectHref, OrgHref string
}

func charsText(ctx context.Context, n, max int) string {
	return textos.IssuesIRespDe.T(ctx, idioma.Numero(ctx, n), idioma.Numero(ctx, max))
}
