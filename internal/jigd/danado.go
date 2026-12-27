package jigd

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// codeDamaged es lo que contesta jig cuando algo que tiene guardado no es lo que se guardó (un disco que falla, un archivo cortado).
const codeDamaged = "Corrupt"

// reasonNotOpened es el `details.reason` de un proyecto que está en jig pero no abrió: le falta un archivo o no se lee.
const reasonNotOpened = "project_failed"

// IsDamaged dice si jig encontró dañado algo que tenía guardado, o el proyecto entero. Repetir la petición no lo arregla.
func IsDamaged(err error) bool {
	var e *Error
	return errors.As(err, &e) && !e.NotJig && (e.Code == codeDamaged || e.Reason() == reasonNotOpened)
}

// noteDamaged apunta que una lectura o una copia encontró algo dañado. Lo demás no cuenta: en una subida, lo roto puede ser lo que
// llega y no lo guardado.
func (c *Client) noteDamaged(ctx context.Context, op, project string, err error) {
	if !IsDamaged(err) || !readOnlyOps[op] && op != "project_copy" {
		return
	}
	c.damagedAt.Store(time.Now().UnixNano())
	slog.ErrorContext(ctx, "jig encontró dañado algo guardado", "operación", op, "proyecto", project, "error", err) // idioma: no (registro)
}

// DamagedAt es la última vez que jig encontró dañado algo guardado desde que arrancó jighub; cero si ninguna.
func (c *Client) DamagedAt() time.Time {
	if at := c.damagedAt.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}
