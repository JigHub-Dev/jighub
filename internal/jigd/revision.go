package jigd

import (
	"context"
	"fmt"

	"jighub/internal/textos"
)

// Revisión exigida (reglas de organización, docs/diseno/reglas-de-organizacion.md): en un proyecto que la pide, al tronco
// principal solo entra una propuesta que une una persona que no la escribió. jighub la hace cumplir aquí, en la única puerta por
// la que habla con jig, así que un camino nuevo nace cerrado. Quien entra por `jig land` no pasa por aquí: su token no lleva
// `land` (internal/tokens/exchange.go).
//
// Entra sin revisión la reversión exacta que calcula jig de un cambio (esperar no arregla un tronco roto). Revertir una
// reversión, también la del verificador, vuelve a meter código: va por propuesta. jig no deja entrar una reversión que choca:
// lo que se arregla a mano llega como un cambio normal. También quedan fuera los troncos cortos de las propuestas, los ensayos,
// el historial con el que nace un proyecto y lo que no lleva archivos.

// ReviewMessage es lo que se le dice a quien intenta entrar directo.
const ReviewMessage = "Este proyecto exige revisión: al tronco solo entra una propuesta que une otra persona. No cambió nada; sube el cambio como propuesta." // idioma: no (la API; la web usa Mensaje)

// reviewRevertMessage es la negativa a revertir una reversión.
const reviewRevertMessage = "Este proyecto exige revisión y @%d es una reversión: revertirla vuelve a meter código en el tronco. No cambió nada; ponlo con una propuesta." // idioma: no (la API; la web usa Mensaje)

// ReviewError es la negativa por la revisión exigida. Para jig-errores es un Forbidden. Msg vacío es ReviewMessage.
type ReviewError struct {
	Op, Msg string
	Reverts uint64 // en la negativa a revertir una reversión, cuál
}

// Mensaje es UserMessage en el idioma de ctx.
func (e *ReviewError) Mensaje(ctx context.Context) string {
	switch {
	case e.Reverts != 0:
		return textos.EntregaEExigeRevisionReversion.T(ctx, e.Reverts)
	case e.Msg == "":
		return textos.EntregaEExigeRevision.T(ctx)
	}
	return e.Msg
}

func (e *ReviewError) Error() string { return "jigd " + e.Op + ": " + e.UserMessage() }
func (e *ReviewError) UserMessage() string {
	if e.Msg == "" {
		return ReviewMessage
	}
	return e.Msg
}
func (e *ReviewError) Unwrap() error {
	return &Error{Op: e.Op, Code: "Forbidden", Message: e.UserMessage()}
}

type reviewedKey struct{}

// Reviewed marca la petición que entra una propuesta cuya unión ya se comprobó: la hace una persona que no la escribió. Solo la
// pone proposals.MergeSeen.
func Reviewed(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewedKey{}, true)
}

// ReviewRequired dice si un proyecto de jig exige revisión.
type ReviewRequired func(ctx context.Context, project string) (bool, error)

// RequireReview fija con qué se pregunta. La pone el servidor al arrancar.
func (c *Client) RequireReview(required ReviewRequired) { c.review.Store(&required) }

// exactRevert son los argumentos de la reversión que calcula jig sola. Con cualquier otro (una resolución puesta a mano) ya no
// es solo deshacer.
// Confirmar un borrado grande no cambia lo que jig calcula: sigue siendo solo deshacer.
var exactRevert = map[string]bool{"project": true, "tx": true, "motive": true, "task": true, "notes": true, "agent": true, "human": true, "dry_run": true, "allow_mass_delete": true}

// entersPrincipal dice si la petición mete contenido nuevo en el tronco principal.
func entersPrincipal(ctx context.Context, op string, args map[string]any) bool {
	if op == "approve" || !changesTrunk(op, args) {
		return false
	}
	if op == "revert" { // solo la que no es exacta; la exacta la mira CheckRevert
		exact := true
		for k := range args {
			exact = exact && exactRevert[k]
		}
		if exact {
			return false
		}
	}
	return trunkAsked(ctx, args) == Principal
}

// reviewGate corta lo que entraría sin revisión en un proyecto que la exige. Si no se puede saber, no pasa.
func (c *Client) reviewGate(ctx context.Context, op string, args map[string]any) error {
	project, _ := args["project"].(string)
	if op == "revert" && !entersPrincipal(ctx, op, args) { // la exacta: depende de qué se revierte
		tx, _ := args["tx"].(uint64)
		if dry, _ := args["dry_run"].(bool); dry || (TrunkOf(ctx) != "" && TrunkOf(ctx) != Principal) {
			return nil
		}
		return c.CheckRevert(ctx, project, tx)
	}
	if !entersPrincipal(ctx, op, args) || ctx.Value(reviewedKey{}) != nil {
		return nil
	}
	need, err := c.reviewNeeded(ctx, project)
	if err != nil {
		return err
	}
	if need {
		return &ReviewError{Op: op}
	}
	return nil
}

func (c *Client) reviewNeeded(ctx context.Context, project string) (bool, error) {
	required := c.review.Load()
	if required == nil {
		return false, nil
	}
	need, err := (*required)(ctx, project)
	if err != nil {
		return false, fmt.Errorf("%w: no se pudo saber si el proyecto exige revisión: %w", ErrUnavailable, err) // idioma: no (error interno)
	}
	return need, nil
}

// CheckRevert es la negativa (*ReviewError) a revertir @tx sin revisión, o nil si la reversión exacta puede entrar. La pantalla
// la pregunta antes de ofrecer el botón.
func (c *Client) CheckRevert(ctx context.Context, project string, tx uint64) error {
	need, err := c.reviewNeeded(ctx, project)
	if err != nil || !need {
		return err
	}
	show, err := c.Show(ctx, project, tx)
	if err != nil {
		return err
	}
	if show.Kind.Type == "revert" {
		return &ReviewError{Op: "revert", Msg: fmt.Sprintf(reviewRevertMessage, tx), Reverts: tx}
	}
	return nil
}
