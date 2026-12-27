package jigd

// Proyectos enlazados (`jig push`): jig los tiene en solo recibir y rechaza cualquier otra escritura de código con
// `linked_receive_only`. `push_state` dice si uno lo está. Un jigd que lo tiene anuncia `history_push` en `ping`.
// Desde la 308 se pueden desenlazar (`push_unlink`, sin vuelta atrás) y `push_state` trae `unlinked`: con uno anterior el
// campo no viene y no se ofrece.

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"jighub/internal/authz"
)

// CapHistoryPush es la capacidad de `ping` de un jigd con `jig push`.
const CapHistoryPush = "history_push"

func init() {
	readOnlyOps["push_state"] = true
	notRouted["push_state"] = true
	writeOps["push_unlink"] = true
	notRouted["push_unlink"] = true
}

type linkedSeen struct {
	linked     bool
	unlinkable bool // enlazado, y el jigd sabe desenlazarlo
	until      time.Time
}

type linkedCache struct{ byProject sync.Map } // nombre en jig → linkedSeen

// ReceiveOnly dice si el proyecto está enlazado. Sin `jig push` en jigd no pregunta nada. Si jig no contesta vale lo último
// que dijo y, sin nada, que no: la escritura la rechaza él de todos modos.
func (c *Client) ReceiveOnly(ctx context.Context, project string) bool {
	return c.linkState(ctx, project).linked
}

// ReceiveOnlyNow es ReceiveOnly sin fiarse de un «no» guardado: `jig push` va directo a jigd y jighub no ve cuándo enlaza el
// proyecto. Para quien pregunta por uno solo (su detalle, «qué puedo»); lo que conteste queda guardado para los demás.
func (c *Client) ReceiveOnlyNow(ctx context.Context, project string) bool {
	if c != nil {
		if v, ok := c.linked.byProject.Load(project); ok && !v.(linkedSeen).linked {
			c.linked.byProject.CompareAndDelete(project, v)
		}
	}
	return c.ReceiveOnly(ctx, project)
}

// Unlinkable dice si el proyecto está enlazado y este jigd sabe desenlazarlo.
func (c *Client) Unlinkable(ctx context.Context, project string) bool {
	return c.linkState(ctx, project).unlinkable
}

func (c *Client) linkState(ctx context.Context, project string) linkedSeen {
	if c == nil || project == "" || !c.historyPush(ctx) {
		return linkedSeen{}
	}
	var last linkedSeen
	if v, ok := c.linked.byProject.Load(project); ok {
		last = v.(linkedSeen)
	}
	if time.Now().Before(last.until) {
		return last
	}
	ctx, cancel := context.WithTimeout(ctx, freezeCapTimeout)
	defer cancel()
	var out struct {
		LinkedOrigin *string `json:"linked_origin"`
		Unlinked     *bool   `json:"unlinked"`
	}
	if err := c.Call(freezeContext(ctx), "push_state", map[string]any{"project": project}, &out); err != nil {
		return last
	}
	// Desenlazado, `linked_origin` sigue: lo que manda es `unlinked`.
	linked := out.LinkedOrigin != nil && (out.Unlinked == nil || !*out.Unlinked)
	seen := linkedSeen{linked, linked && out.Unlinked != nil, time.Now().Add(freezeCapTTL)}
	c.linked.byProject.Store(project, seen)
	return seen
}

// ErrNotUnlinkable: el proyecto no está enlazado (o ya se desenlazó), o el jigd es anterior a la 308.
var ErrNotUnlinkable = errors.New("jigd: el proyecto no se puede desenlazar") // idioma: no, quien llama pone su texto

// Unlink desenlaza el proyecto de su origen: deja de recibir subidas y admite cambios propios. No tiene vuelta atrás.
func (c *Client) Unlink(ctx context.Context, project string) error {
	c.linked.byProject.Delete(project) // se decide con lo que jig diga ahora
	if !c.Unlinkable(ctx, project) {
		return ErrNotUnlinkable
	}
	err := c.Call(ctx, "push_unlink", map[string]any{"project": project, "confirm": project}, nil)
	c.linked.byProject.Delete(project) // hecho o no, la próxima pregunta va a jig
	return err
}

// historyPush aprovecha el `ping` que ya se guarda para las ventanas (congelacion_jigd.go).
func (c *Client) historyPush(ctx context.Context) bool {
	if _, _, err := c.freezeCaps(ctx); err != nil {
		return false
	}
	c.freezeCap.mu.Lock()
	defer c.freezeCap.mu.Unlock()
	return c.freezeCap.push
}

// linkedRefusal vuelve la negativa de jig a escribir en un proyecto enlazado en la frase que lee la persona, como
// frozenRefusal: sale como ClosedGate, que web, API y MCP ya enseñan tal cual, y no parece un choque de edición.
func linkedRefusal(err error) error {
	var e *Error
	var d struct {
		Reason string `json:"reason"`
	}
	if !errors.As(err, &e) || e.Code != "Conflict" || json.Unmarshal(e.Details, &d) != nil || d.Reason != authz.ReceiveOnlyCode {
		return err
	}
	return &ClosedGate{Motivo: authz.ReceiveOnlyPhrase}
}
