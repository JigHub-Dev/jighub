package jigd

import "context"

// runner_revoke (P16 de jig, §2.2): jighub avisa de que un runner queda revocado para que jigd deje de aceptarle resultados antes de
// que caduque su token. Por el socket local llega sin más. Por red pide runnerRevokeScope.
func init() { writeOps["runner_revoke"] = true }

// runnerRevokeScope es el alcance con el que jighub pide `runner_revoke` por red, y el único sitio donde ponerlo. jig lo clasifica
// hoy como `all:admin` (@169), que jighub no pide para esto; a jig se le pidió uno propio y estrecho (docs/PETICIONES-A-JIG.md, D7).
// Vacío: por red no se envía, y el runner queda cortado al caducar su token (5 minutos como mucho), que ya no se le renueva.
const runnerRevokeScope = ""

// RunnerRevoked es la respuesta de `runner_revoke`.
type RunnerRevoked struct {
	Revoked  bool `json:"revoked"`
	Requeued int  `json:"requeued"` // trabajos que tenía y vuelven a la cola
}

// RevokeRunner revoca un runner en jigd. `id` es su `sub` entero (`runner:<id>`). A uno que nunca pidió trabajo jigd no lo
// conoce y contesta NotFound: no queda anotado, y su token caduca solo.
func (c *Client) RevokeRunner(ctx context.Context, id, reason string) (RunnerRevoked, error) {
	var out RunnerRevoked
	err := c.Call(ctx, "runner_revoke", map[string]any{"id": id, "reason": reason}, &out)
	return out, err
}
