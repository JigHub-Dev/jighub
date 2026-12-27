package jigd

// `revert` (P16 §4.10): jig deshace un @N sobre la punta, con unión en tres vías y sin carpeta de trabajo. El registro queda de
// clase `revert` con `of`, el motivo termina en «(revierte @N)» y, si choca con lo que entró después, no entra nada.

import (
	"context"
	"encoding/json"
	"errors"
)

// CapRevert es la capacidad que `ping` anuncia cuando jigd tiene la operación `revert`.
const CapRevert = "revert"

func init() { writeOps["revert"], repetiblePorID["revert"] = true, true }

// RevertInput son los argumentos de `revert`. Por red, jig toma `agent` y `human` del token.
type RevertInput struct {
	Project string
	// Trunk es el tronco donde se revierte; "" es principal.
	Trunk               string
	Tx                  uint64
	Motive, Task, Notes string
	Agent, Human        string
	// AllowMassDelete salta el freno de borrado masivo de jig: solo cuando quien revierte lo confirmó.
	AllowMassDelete bool
}

func (in RevertInput) args() map[string]any {
	args := map[string]any{"project": in.Project, "tx": in.Tx, "motive": in.Motive}
	if in.AllowMassDelete {
		args["allow_mass_delete"] = true
	}
	for k, v := range map[string]string{"task": in.Task, "notes": in.Notes, "agent": in.Agent, "human": in.Human} {
		if v != "" {
			args[k] = v
		}
	}
	return args
}

// Reverted es lo que devuelve `revert`.
type Reverted struct {
	Landed bool   `json:"landed"`
	Tx     uint64 `json:"tx"`
	// NothingToLand dice que la punta ya no contiene el cambio.
	NothingToLand bool            `json:"nothing_to_land"`
	Pending       json.RawMessage `json:"pending"`
	Approval      string          `json:"approval"`
}

// IsPending dice si una zona protegida retuvo la reversión para aprobación.
func (r Reverted) IsPending() bool { return held(r.Pending) }

// RevertRehearsal es lo que devuelve `revert` con `dry_run`.
type RevertRehearsal struct {
	Rehearsal
	// Files son las rutas del @N que se desharía.
	Files []RevertFile `json:"files"`
	// Later son los cambios posteriores que tocan alguna de esas rutas, del más viejo al más nuevo y sin recortar.
	Later []LaterChange `json:"later"`
}

// RevertFile es una ruta del @N que se ensaya revertir.
type RevertFile struct {
	Path string `json:"path"`
	Op   string `json:"op"` // add | modify | delete
}

// LaterChange es un cambio posterior que toca rutas del que se ensaya revertir.
type LaterChange struct {
	Tx     uint64   `json:"tx"`
	Agent  string   `json:"agent"`
	Motive string   `json:"motive"`
	Task   string   `json:"task"`
	Paths  []string `json:"paths"`
}

// Revert deshace @in.Tx. Puede tardar: el servidor compila antes de contestar. Un choque es `Conflict` (ver ConflictOf).
func (c *Client) Revert(ctx context.Context, in RevertInput) (Reverted, error) {
	var out Reverted
	if err := c.requireRevert(ctx); err != nil {
		return out, err
	}
	err := c.Call(WithTrunk(ctx, in.Trunk), "revert", in.args(), &out)
	return out, err
}

// RevertDryRun pregunta qué haría `revert` sin escribir nada: el choque viene en la respuesta, no como error.
func (c *Client) RevertDryRun(ctx context.Context, in RevertInput) (RevertRehearsal, error) {
	var out RevertRehearsal
	if err := c.requireRevert(ctx); err != nil {
		return out, err
	}
	args := in.args()
	args["dry_run"] = true
	if err := c.Call(WithTrunk(ctx, in.Trunk), "revert", args, &out); err != nil {
		return out, err
	}
	if !out.DryRun {
		return out, errors.New("jigd no contestó como a un ensayo de reversión") // idioma: no (error interno)
	}
	return out, nil
}

func (c *Client) requireRevert(ctx context.Context) error {
	return c.requireCapability(ctx, "revert", CapRevert, "no sabe revertir cambios") // idioma: no (va al registro; en pantalla, Plain)
}
