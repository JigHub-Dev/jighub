package jigd

import (
	"context"
	"encoding/json"
	"time"
)

// Lo que jighub necesita de jig para Propuestas, Troncos, Marcadores y Versiones. Marcadores (P2), troncos (P1; trunk.go) y
// autoría delegada (P3.1) ya están en jig y se usan tal cual dice docs/PROTOCOLO.md.
func init() {
	for _, op := range []string{"markers", "trunks"} {
		readOnlyOps[op] = true
	}
	for _, op := range []string{"mark_create", "mark_move", "mark_delete", "trunk_create", "trunk_close"} {
		writeOps[op] = true
	}
}

// landTimeout es el plazo de un `land`: el servidor corre el `check` del proyecto antes de contestar.
const landTimeout = 5 * time.Minute

// timeoutFor da el plazo de una operación: `land` espera al `check` del proyecto; el resto, el plazo normal del cliente.
func (c *Client) timeoutFor(op string) time.Duration {
	switch op {
	case "land", "graft", "revert":
		return landTimeout
	case "project_copy":
		return copyTimeout
	case "project_delete":
		return deleteTimeout
	case "git_push": // un `land` por confirmación: puede traer cientos de golpe
		return importTimeout
	case "git_bundle":
		return bundleTimeout
	}
	if importOps[op] {
		return importTimeout
	}
	return c.timeout
}

// ---------- P2: marcadores (ya en jig) ----------

// MarkerInfo es un marcador personalizado tal como lo da `markers`.
type MarkerInfo struct {
	Name       string          `json:"name"`
	Kind       string          `json:"kind"` // fixed | moving
	Tx         uint64          `json:"tx"`
	Reason     string          `json:"reason"`
	CreatedBy  string          `json:"created_by"`
	CreatedMs  int64           `json:"created_ms"`
	Protected  bool            `json:"protected"`
	Rule       json.RawMessage `json:"rule"`
	RevertedBy *uint64         `json:"reverted_by"`
	Warning    string          `json:"warning"`
}

// ReservedMarker es uno de los que pone el servidor (`verde`, `verde-completo`, `punta`); Tx es nil si aún no hay verde.
type ReservedMarker struct {
	Name string  `json:"name"`
	Tx   *uint64 `json:"tx"`
}

// MarkersResult es la respuesta de `markers` sin `name`.
type MarkersResult struct {
	Project  string           `json:"project"`
	Tip      uint64           `json:"tip"`
	Reserved []ReservedMarker `json:"reserved"`
	Markers  []MarkerInfo     `json:"markers"`
	Deleted  []string         `json:"deleted"`
}

// Markers lista los marcadores del tronco (`@verde` y compañía aparte, en Reserved).
func (c *Client) Markers(ctx context.Context, project string) (MarkersResult, error) {
	var out MarkersResult
	err := c.Call(ctx, "markers", map[string]any{"project": project}, &out)
	return out, err
}

// MarkCreate crea un marcador fijo o móvil que apunta a @tx. Un nombre en uso o ya borrado es `Conflict`.
func (c *Client) MarkCreate(ctx context.Context, project, name, kind string, tx uint64, reason, by string) error {
	return c.Call(ctx, "mark_create", map[string]any{"project": project, "name": name, "kind": kind, "tx": tx, "reason": reason, "agent": by}, nil)
}

// MarkDelete borra un marcador (fijo o móvil); la historia queda y el nombre no se reutiliza. Uno protegido pide `mark_protected`.
func (c *Client) MarkDelete(ctx context.Context, project, name, reason, by string) error {
	return c.Call(ctx, "mark_delete", map[string]any{"project": project, "name": name, "reason": reason, "agent": by}, nil)
}

// MarkMove mueve un marcador móvil a @tx (uno fijo es `Conflict`).
func (c *Client) MarkMove(ctx context.Context, project, name string, tx uint64, reason, by string) error {
	return c.Call(ctx, "mark_move", map[string]any{"project": project, "name": name, "tx": tx, "reason": reason, "agent": by}, nil)
}
