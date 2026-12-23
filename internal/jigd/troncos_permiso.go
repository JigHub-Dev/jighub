package jigd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// En qué troncos puede entrar quien pide (internal/tokens/troncos.go). jighub lo mira aquí, en la única puerta por la que habla
// con jig, así que un camino nuevo nace cerrado. Quien entra con `jig` lo limita su token (`land:<tronco>`), si jigd lo entiende.

// CapLandTrunkScope es lo que anuncia en `ping` un jigd que entiende `project:<p>:land:<tronco>`.
const CapLandTrunkScope = "land_trunk_scope"

// TrunkAllowed devuelve la frase del rechazo si la cuenta de ctx no puede escribir en ese tronco del proyecto de jig, o vacío.
type TrunkAllowed func(ctx context.Context, project, trunk string) (string, error)

// RequireTrunk fija con qué se pregunta. La pone el servidor al arrancar.
func (c *Client) RequireTrunk(allowed TrunkAllowed) { c.trunkAllowed.Store(&allowed) }

// trunkGate niega lo que escribiría en un tronco donde quien pide no puede entrar. El tronco de una propuesta es trabajo en
// curso: lo que se limita es adonde se une.
func (c *Client) trunkGate(ctx context.Context, op string, args map[string]any) error {
	switch op {
	case "land":
		if files, ok := args["files"].([]map[string]any); ok && len(files) == 0 {
			return nil
		}
		if files, ok := args["files"].([]any); ok && len(files) == 0 { // la sonda de actas.go
			return nil
		}
	case "graft", "revert", "git_push", "approve":
	default:
		return nil
	}
	if dry, _ := args["dry_run"].(bool); dry {
		return nil
	}
	ask := c.trunkAllowed.Load()
	project, _ := args["project"].(string)
	if ask == nil || *ask == nil || project == "" {
		return nil
	}
	trunk := TrunkOf(ctx)
	if named, ok := args["trunk"].(string); ok {
		trunk = named
	}
	if trunk == "" {
		trunk = Principal
	}
	if strings.HasPrefix(trunk, "propuesta/") {
		return nil
	}
	msg, err := (*ask)(ctx, project, trunk)
	if err != nil { // no un Forbidden: hay trabajos que lo dan por definitivo
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if msg != "" {
		return &ClosedGate{Motivo: msg}
	}
	return nil
}

type trunkScopeSeen struct {
	at    time.Time
	known bool
}

// trunkScopeTTL es cuánto se recuerda la respuesta: tras actualizar (o volver atrás) jigd, los tokens la notan en ese plazo.
const trunkScopeTTL = 30 * time.Second

// LandTrunkScope dice si jigd entiende `land:<tronco>`. Un error no es un «no»: quien emite no da entonces `land`.
func (c *Client) LandTrunkScope(ctx context.Context) (bool, error) {
	if seen := c.trunkScope.Load(); seen != nil && time.Since(seen.at) < trunkScopeTTL {
		return seen.known, nil
	}
	caps, err := c.capabilities(ctx)
	if err != nil {
		return false, err
	}
	known := slices.Contains(caps, CapLandTrunkScope)
	c.trunkScope.Store(&trunkScopeSeen{at: time.Now(), known: known})
	return known, nil
}
