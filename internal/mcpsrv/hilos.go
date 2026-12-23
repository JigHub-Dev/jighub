package mcpsrv

// resolve_thread: resolver o reabrir un hilo de un cambio @N o de una propuesta. Es PUT y DELETE …/comments/{id}/resolved: quién
// puede (un agente, solo los hilos que abrió él) lo decide la API.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type threadInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	ThreadID string `json:"thread_id" jsonschema:"el hilo, como lo enseña get_review"`
	Reopen   bool   `json:"reopen,omitempty" jsonschema:"true: reabre un hilo resuelto"`
}

func registerThreads(srv *mcp.Server, s *session) {
	add(srv, "resolve_thread", "Resolver un hilo", "Resuelve o reabre un hilo tuyo de un @N o propuesta; en los demás contesta «hecho en @N» con comment.", false, s.resolveThread)
}

func (s *session) resolveThread(ctx context.Context, in threadInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if (in.Change > 0) == (in.Proposal > 0) {
		return "", errors.New("di exactamente uno: change o proposal")
	}
	id, err := uuid.Parse(in.ThreadID)
	if err != nil {
		return "", errors.New("«thread_id» no es el identificador de un hilo")
	}
	path := base + "/changes/" + strconv.FormatUint(in.Change, 10)
	if in.Proposal > 0 {
		path = base + "/proposals/" + strconv.Itoa(in.Proposal)
	}
	method, done := http.MethodPut, "Hilo resuelto."
	if in.Reopen {
		method, done = http.MethodDelete, "Hilo reabierto."
	}
	return done, s.call(ctx, method, path+"/comments/"+id.String()+"/resolved", nil, nil)
}
