package mcpsrv

// queue_order: ordenar varios issues de la cola de una vez (POST …/queue/order), como `jh cola ordenar`.

import (
	"context"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type queueOrderInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Numbers  []int  `json:"numbers,omitempty" jsonschema:"de 1 a 100 issues de la cola, en el orden en que deben salir (o plan)"`
	Plan     int    `json:"plan,omitempty" jsonschema:"número de un issue: pone delante todo lo suyo que esté en la cola"`
	Priority string `json:"priority,omitempty" jsonschema:"alta, normal o baja, para todos ellos; sin ella cada uno conserva la suya"`
}

func registerQueueOrder(srv *mcp.Server, s *session) {
	add(srv, "queue_order", "Ordenar la cola en bloque", "Pone delante varios issues de la cola, en el orden que des, o un plan entero, y si se pide les cambia la prioridad. Solo con el token de una persona que hace triaje.", false, s.queueOrder)
}

func (s *session) queueOrder(ctx context.Context, in queueOrderInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if len(in.Numbers) > 0 {
		body["numbers"] = in.Numbers
	}
	if in.Plan > 0 {
		body["plan"] = in.Plan
	}
	if in.Priority != "" {
		body["priority"] = in.Priority
	}
	var out struct {
		Done      []int `json:"done"`
		NotQueued []int `json:"not_queued"`
		Mixed     bool  `json:"mixed"`
	}
	if err := s.post(ctx, base+"/queue/order", body, &out); err != nil {
		return "", err
	}
	list := func(ns []int) string {
		x := make([]string, len(ns))
		for k, n := range ns {
			x[k] = "#" + strconv.Itoa(n)
		}
		return strings.Join(x, " ")
	}
	msg := "No había nada que ordenar en la cola."
	if len(out.Done) > 0 {
		msg = "Delante, en este orden: " + list(out.Done) + "."
	}
	if out.Mixed {
		msg += " Son de varias prioridades: salen por prioridad y el orden vale dentro de cada una."
	}
	if len(out.NotQueued) > 0 {
		msg += " No están en la cola: " + list(out.NotQueued) + "."
	}
	return msg, nil
}
