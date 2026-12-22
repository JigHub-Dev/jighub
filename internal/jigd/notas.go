package jigd

import "context"

// Las notas de un @N (`note`) son la copia en jig de la revisión posterior (internal/review). jig las firma con un solo campo,
// `agent`: por red pone ahí el `sub` del token, diga lo que diga el cuerpo, y el token es de quien revisa; por el socket vale lo
// declarado. De las dos formas la nota sale a su nombre.

func init() { writeOps["note"] = true }

// Note añade a la ficha del @tx de `principal` una nota firmada por `by` y devuelve su id (`N3`). jig no deja editarla ni borrarla.
func (c *Client) Note(ctx context.Context, project string, tx uint64, kind, text, by string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.note(ctx, by, map[string]any{"project": project, "tx": tx, "kind": kind, "text": text}, &out)
	return out.ID, err
}

// ResolveNote cierra el reparo `id` a nombre de `by`. Cerrar uno ya cerrado no es un error.
func (c *Client) ResolveNote(ctx context.Context, project, id, by string) error {
	return c.note(ctx, by, map[string]any{"project": project, "resolve": id}, nil)
}

func (c *Client) note(ctx context.Context, by string, args map[string]any, out any) error {
	args["agent"] = by
	return c.Call(WithIdentity(WithTrunk(ctx, ""), Identity{Handle: by}), "note", args, out)
}
