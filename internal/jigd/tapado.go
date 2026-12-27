package jigd

// El motivo y la tarea de `jig land`, los nombres de las pruebas y lo que dice un fallo, leídos para quien no es miembro, llevan
// las claves tapadas (internal/tapado). Va aquí porque toda lectura de jig pasa por Call.

import (
	"context"

	"jighub/internal/tapado"
)

// SetTapado dice quién lee un proyecto de jig sin ser miembro (tapado/ajeno.DeJig).
func (c *Client) SetTapado(fuera func(ctx context.Context, project string) bool) {
	if c != nil {
		c.fuera.Store(&fuera)
	}
}

func (c *Client) deFuera(ctx context.Context, project string) bool {
	if project == "" || tapado.EsSistema(ctx) { // lo que se guarda es de todos; se tapa al enseñarlo
		return false
	}
	f := c.fuera.Load()
	return f != nil && (*f)(ctx, project)
}

// Call envía una operación permitida y decodifica `result` en out (puede ser nil). Lo leído sale con las claves tapadas para
// quien no es miembro.
func (c *Client) Call(ctx context.Context, op string, args map[string]any, out any) error {
	project, _ := args["project"].(string)
	if err := c.callMedido(ctx, op, args, out); err != nil || !readOnlyOps[op] {
		c.noteDamaged(ctx, op, project, err)
		return err
	}
	c.tapar(ctx, project, out)
	return nil
}

// Vista distingue en una caché lo leído para quien mira en ctx: lo que lee quien no es miembro va tapado.
func (c *Client) Vista(ctx context.Context, project string) string {
	if c.deFuera(ctx, project) {
		return "|tapado"
	}
	return ""
}

// tapar marca las claves del motivo, la tarea, las pruebas y lo que dice un fallo de una respuesta, si quien mira no es miembro.
func (c *Client) tapar(ctx context.Context, project string, out any) {
	tapado.Campos(out, func() bool { return c.deFuera(ctx, project) }, "motive", "task", "lastmotive", "notes", "backpaths",
		"test", "tests", "summary", "said", "failures")
}
