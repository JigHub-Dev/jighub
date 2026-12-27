package jigd

// jig no dice si deja declarar autores (`act_as`) sin pedir un cambio (docs/PETICIONES-A-JIG.md A25). Rodeo: un `land` de ensayo
// (`dry_run`) sin archivos y con `author`. jig comprueba el permiso y no escribe nada: contesta `Forbidden` o el ensayo. Se
// pregunta una vez por proceso de jigd, que lee `[delegates]` solo al arrancar. Cuando jig lo publique (A25), se borra este archivo
// salvo NeedsActAs y se lee ese dato.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// NeedsActAs dice si jig rechazó la petición por falta del permiso `act_as`.
func NeedsActAs(err error) bool {
	var je *Error
	return errors.As(err, &je) && je.Code == "Forbidden" && strings.Contains(string(je.Details), `"act_as"`)
}

type actAsProbe struct {
	mu      sync.Mutex
	pid     int // proceso de jigd al que se le preguntó; 0: todavía a ninguno
	allowed bool
}

// ActAsAllowed dice si jig deja que jighub declare el autor de un cambio ajeno. Por red el permiso va en cada token, que emite el
// propio jighub para quien une (internal/jigdauth): no hay nada que preguntar.
func (c *Client) ActAsAllowed(ctx context.Context, project string) (bool, error) {
	if c.net != nil {
		return true, nil
	}
	ctx = WithTrunk(ctx, "")
	var ping struct {
		PID int `json:"pid"`
	}
	if err := c.Call(ctx, "ping", nil, &ping); err != nil {
		return false, err
	}
	c.actAs.mu.Lock()
	defer c.actAs.mu.Unlock()
	if ping.PID != 0 && c.actAs.pid == ping.PID {
		return c.actAs.allowed, nil
	}
	last, err := c.Log(ctx, project, 0, 0, 1)
	if err != nil {
		return false, err
	}
	const what = "Comprobar si jighub puede declarar autores (act_as)" // idioma: no (registro)
	var out struct {
		DryRun bool `json:"dry_run"`
	}
	err = c.Call(ctx, "land", map[string]any{"project": project, "base": fmt.Sprintf("@%d", last.Tip), "files": []any{},
		"motive": what, "task": what, "agent": "jighub", "author": "jighub-comprobacion", "dry_run": true}, &out)
	switch {
	case NeedsActAs(err):
		c.actAs.allowed = false
	case err != nil:
		return false, err
	case !out.DryRun:
		return false, errors.New("jigd no contestó como a un ensayo de `land`") // idioma: no (registro)
	default:
		c.actAs.allowed = true
	}
	c.actAs.pid = ping.PID
	return c.actAs.allowed, nil
}
