package jigd

import (
	"context"
	"fmt"
	"strings"
)

// Ventanas de congelación (internal/congelacion, docs/diseno/VENTANAS-DE-CONGELACION.md): fechas en que un tronco no admite
// cambios. jighub las hace cumplir aquí, en la única puerta por la que habla con jig, así que un camino nuevo nace cerrado.
// Quien entra con `jig` no pasa por aquí: con un jigd que anuncie `freeze_windows` lo frena jig (congelacion_jigd.go); con uno
// anterior, en una ventana de todo el proyecto su token no lleva `land`, y la de un solo tronco no se le puede negar.

// Frozen pregunta si la cuenta de ctx puede escribir ahora en ese tronco del proyecto de jig; devuelve la frase del rechazo o
// vacío. op vacío es solo preguntar (no queda en la auditoría).
type Frozen func(ctx context.Context, project, trunk, op string) (string, error)

// RequireThaw fija con qué se pregunta. La pone el servidor al arrancar.
func (c *Client) RequireThaw(frozen Frozen) { c.frozen.Store(&frozen) }

// CheckThaw es la pregunta antes de empezar algo que acabaría en una negativa (unir una propuesta).
func (c *Client) CheckThaw(ctx context.Context, project, trunk string) error {
	return c.thawed(ctx, project, trunk, "")
}

func (c *Client) thawed(ctx context.Context, project, trunk, op string) error {
	ask := c.frozen.Load()
	if ask == nil || *ask == nil || project == "" || strings.HasPrefix(trunk, "propuesta/") {
		return nil // el tronco corto de una propuesta es trabajo en curso: lo que se congela es adonde se une
	}
	msg, err := (*ask)(ctx, project, trunk, op)
	if err != nil { // no un Forbidden: hay trabajos que lo dan por definitivo
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if msg != "" {
		return &ClosedGate{Motivo: msg}
	}
	return nil
}

// changesTrunk dice si la petición mete algo en un tronco. Es la misma regla para las tres puertas: la congelación, los troncos
// donde puede entrar quien pide (troncos_permiso.go) y la revisión (revision.go).
func changesTrunk(op string, args map[string]any) bool {
	switch op {
	case "land":
		switch files := args["files"].(type) {
		case []map[string]any:
			if len(files) == 0 {
				return false
			}
		case []any: // la sonda de actas.go
			if len(files) == 0 {
				return false
			}
		}
	case "graft", "revert", "approve":
	default:
		return false
	}
	dry, _ := args["dry_run"].(bool)
	return !dry
}

// trunkAsked es el tronco al que va la petición: el que nombra o, si no, el de ctx.
func trunkAsked(ctx context.Context, args map[string]any) string {
	trunk := TrunkOf(ctx)
	if named, ok := args["trunk"].(string); ok {
		trunk = named
	}
	if trunk == "" {
		return Principal
	}
	return trunk
}

// freezeGate niega lo que cambiaría un tronco congelado.
func (c *Client) freezeGate(ctx context.Context, op string, args map[string]any) error {
	if !changesTrunk(op, args) {
		return nil
	}
	project, _ := args["project"].(string)
	return c.thawed(ctx, project, trunkAsked(ctx, args), op)
}
