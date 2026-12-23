package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
)

// QuestionsVM es el dato de la página «Preguntas» de un proyecto.
type QuestionsVM struct {
	vbase.Page
	Base            string // /org/proyecto
	Waiting, Closed []vbase.QuestionRow
	Proceeded       []vbase.QuestionRow // siguieron sin respuesta y nadie lo ha mirado
	Hours           int                 // lo que espera una pregunta nueva antes de caducar
	CanLimits       bool                // puede cambiar el plazo y los topes
}
