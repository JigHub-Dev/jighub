package jigd

// La cuarentena de jighub (`projects.quarantined_at`) congela además el proyecto en jig, también por el socket local y para lo
// que no pasa por jighub. Lo pide la cola (internal/jobs, revocar_jigd.go).

import (
	"context"
	"time"

	"jighub/internal/authz"
)

// QuarantineReason marca las ventanas que puso la cuarentena: solo esas se quitan al salir de ella.
const QuarantineReason = "jighub:cuarentena"

const (
	quarantineExempt = "jighub"      // jigdauth.ServiceHandle: el servicio aún puede borrar lo que vuelve a eliminarse
	quarantineUntil  = 4102444800000 // 1 de enero de 2100: la quita salir de la cuarentena, no el reloj
)

// SyncQuarantine deja el proyecto de jig congelado (closed) o quita lo que puso la cuarentena. No toca otras ventanas y
// repetirlo no cambia nada.
func (c *Client) SyncQuarantine(ctx context.Context, project string, closed bool) error {
	ctx = authz.AsSystem(ctx)
	on, err := c.FreezeWindows(ctx)
	if err != nil {
		return err
	}
	if !on {
		return outdatedErr("freeze_set", "no guarda ventanas de congelación") // idioma: no (error del protocolo con jigd)
	}
	listed, err := c.Freezes(ctx, project)
	if IsMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var mine []uint64
	for _, f := range listed {
		if f.Reason == QuarantineReason && f.Trunk == "" {
			mine = append(mine, f.ID)
		}
	}
	if closed {
		if len(mine) > 0 {
			return nil
		}
		_, err := c.SetFreeze(ctx, project, JigFreeze{FromMs: time.Now().UnixMilli(), UntilMs: quarantineUntil,
			Exempt: []string{quarantineExempt}, Reason: QuarantineReason})
		return err
	}
	for _, id := range mine {
		if err := c.RemoveFreeze(ctx, project, id); err != nil && !IsMissing(err) {
			return err
		}
	}
	return nil
}
