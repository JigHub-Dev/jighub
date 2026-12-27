package mcpsrv

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type scheduledDeletionInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Cancel  bool   `json:"cancel,omitempty" jsonschema:"true cancela el borrado programado; sin ponerlo, solo dice si lo hay"`
}

func registerScheduledDeletion(srv *mcp.Server, s *session) {
	add(srv, "scheduled_deletion", "Borrado programado de un proyecto", "Si un proyecto se va a borrar y cuándo; con cancel lo cancela (solo si te lo pidieron; pide project.archive). Programar un borrado lo hace una persona en la web.", false, s.scheduledDeletion)
}

func (s *session) scheduledDeletion(ctx context.Context, in scheduledDeletionInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	method := http.MethodGet
	if in.Cancel {
		method = http.MethodDelete
	}
	var out struct {
		Scheduled   bool   `json:"scheduled"`
		DeleteAt    string `json:"delete_at"`
		RequestedBy string `json:"requested_by"`
		Error       string `json:"error"`
	}
	if err := s.call(ctx, method, path+"/deletion", nil, &out); err != nil {
		return "", err
	}
	t := &text{}
	switch {
	case in.Cancel:
		t.line(s.dice("Borrado cancelado: %s ya no se borrará."), in.Project)
	case !out.Scheduled:
		t.line(s.dice("%s no tiene ningún borrado programado."), in.Project)
	default:
		t.line(s.dice("%s se borra el %s; lo pidió @%s."), in.Project, out.DeleteAt, out.RequestedBy)
		if out.Error != "" {
			t.line(s.dice("Último intento: %s"), out.Error)
		}
	}
	return t.finish(), nil
}
