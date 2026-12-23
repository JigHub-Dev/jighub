package jigd

// Proyectos enlazados (`jig push`): jig los tiene en solo recibir y rechaza cualquier otra escritura de código con
// `linked_receive_only`. `push_state` dice si uno lo está. Un jigd que lo tiene anuncia `history_push` en `ping`.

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
}

type linkedSeen struct {
	linked bool
	until  time.Time
}

type linkedCache struct{ byProject sync.Map } // nombre en jig → linkedSeen

// ReceiveOnly dice si el proyecto está enlazado. Sin `jig push` en jigd no pregunta nada. Si jig no contesta vale lo último
// que dijo y, sin nada, que no: la escritura la rechaza él de todos modos.
func (c *Client) ReceiveOnly(ctx context.Context, project string) bool {
	if c == nil || project == "" || !c.historyPush(ctx) {
		return false
	}
	var last linkedSeen
	if v, ok := c.linked.byProject.Load(project); ok {
		last = v.(linkedSeen)
	}
	if time.Now().Before(last.until) {
		return last.linked
	}
	ctx, cancel := context.WithTimeout(ctx, freezeCapTimeout)
	defer cancel()
	var out struct {
		LinkedOrigin *string `json:"linked_origin"`
	}
	if err := c.Call(freezeContext(ctx), "push_state", map[string]any{"project": project}, &out); err != nil {
		return last.linked
	}
	linked := out.LinkedOrigin != nil
	c.linked.byProject.Store(project, linkedSeen{linked, time.Now().Add(freezeCapTTL)})
	return linked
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
