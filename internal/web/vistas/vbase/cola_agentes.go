package vbase

import (
	"jighub/internal/issues"
)

// issueQueueState es lo que la ficha de un issue dice de la cola a quien lo gestiona.
type IssueQueueState struct {
	issues.QueueState
	Cap     issues.QueueCap  // su tope y lo que lleva
	History []issues.Attempt // lo que dejaron quienes lo tuvieron
	// Reverted son los últimos cambios que decían arreglarlo y se revirtieron; RevertedTotal, cuántos hay.
	Reverted      []issues.RevertedTry
	RevertedTotal int
	// Waiting y Why: si está libre, por qué no se reparte y por qué no se lo lleva nadie, como en la cola.
	Waiting string
	Why     []string
	Changed bool // libre y con el texto cambiado desde que se puso: el botón lo vuelve a poner
}
