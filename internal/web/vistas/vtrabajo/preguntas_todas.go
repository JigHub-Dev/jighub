package vtrabajo

import (
	"github.com/google/uuid"
	"jighub/internal/web/vistas/vbase"
	"slices"
)

const (
	AllQuestionsPath = "/preguntas"
	AllQuestionsMax  = 50
)

// AllQuestionsVM es el dato de la página: primero las de tus agentes; después, las de otros donde gestionas issues.
type AllQuestionsVM struct {
	vbase.Page
	Mine, Others []AllQuestionRow
	Proceeded    []AllQuestionRow // siguieron sin respuesta y nadie lo ha mirado
	More         bool             // hay más de las que se enseñan
	Batch        bool             // contestar varias con un solo envío
}

// Answerable son las que quien mira puede contestar, las suyas primero.
func (vm AllQuestionsVM) Answerable() []AllQuestionRow {
	var out []AllQuestionRow
	for _, q := range slices.Concat(vm.Mine, vm.Others) {
		if q.CanAnswer {
			out = append(out, q)
		}
	}
	return out
}

// AllQuestionRow es una pregunta con el proyecto del que viene.
type AllQuestionRow struct {
	vbase.QuestionRow
	Project   string // organización/proyecto
	ProjectID uuid.UUID
}
