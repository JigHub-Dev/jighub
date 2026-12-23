package vbase

import (
	"jighub/internal/issues"
)

// QuestionRow es una pregunta tal como la ve quien mira.
type QuestionRow struct {
	issues.Question
	CanAnswer bool
	Chosen    int // la opción (desde 1) que traía el enlace del correo; 0, ninguna. Solo la señala: no contesta
}
