package community

import (
	"context"
	"errors"

	"jighub/internal/idioma"
)

// Códigos estables de lo que frena una escritura en un proyecto. La API los pone en el JSON de error (`error.code`) para que un
// cliente distinga el caso sin leer el texto; los textos siguen siendo para mostrar tal cual.
const (
	CodeInteractionLimited  = "interaction_limited"  // límite de interacción temporal del proyecto (limits.go)
	CodeParticipationClosed = "participation_closed" // interruptor general: quien mantiene cerró esa vía a quien no es del proyecto (policy.go)
	CodeBlockedInProject    = "blocked_in_project"   // bloqueo de proyecto sobre esta cuenta (moderation.go)
	CodeBlockedInOrg        = "blocked_in_org"       // bloqueo de la organización dueña del proyecto (org_blocks.go)
)

// gateError es un error de userError con el código que lo distingue. errors.As(err, &userError) lo sigue encontrando.
type gateError struct {
	code string
	msg  error
}

func (e *gateError) Error() string { return e.msg.Error() }
func (e *gateError) Unwrap() error { return e.msg }

func gateErr(code string, msg idioma.Texto) error { return &gateError{code: code, msg: userError{msg}} }

// gateData es gateErr para un mensaje con datos.
func gateData(code string, say func(context.Context) string) error {
	return &gateError{code: code, msg: userData(say)}
}

// GateCode da el código de un error de Gate («interaction_limited», «participation_closed»), o "" si no es de los que lo llevan.
func GateCode(err error) string {
	var g *gateError
	if errors.As(err, &g) {
		return g.code
	}
	return ""
}
