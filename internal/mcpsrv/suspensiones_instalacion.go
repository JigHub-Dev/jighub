package mcpsrv

// Suspender una cuenta de la instalación. Levantar la suspensión no está aquí: devuelve accesos y lo hace una persona.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerSuspensionTools(srv *mcp.Server, s *session) {
	add(srv, "suspend_instance_account", "Suspender una cuenta", "Suspende a una persona por abuso: cierra sesiones, tokens, agentes y aplicaciones y deja en privado sus organizaciones sin otra dueña. No borra. Hazlo solo si te lo pidieron; no se levanta por aquí. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.suspendInstanceAccount)
}

type suspendInstanceAccountIn struct {
	Handle string `json:"handle" jsonschema:"nombre de usuario de la persona"`
	Reason string `json:"reason" jsonschema:"motivo de la suspensión"`
}

func (s *session) suspendInstanceAccount(ctx context.Context, in suspendInstanceAccountIn) (string, error) {
	handle := strings.TrimPrefix(strings.TrimSpace(in.Handle), "@")
	if handle == "" || handle == "." || handle == ".." || strings.ContainsAny(handle, "/?#%") {
		return "", errors.New("«handle» es el nombre de usuario")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("di en «reason» por qué se suspende")
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/instance/accounts/"+url.PathEscape(handle)+"/suspend", map[string]string{"reason": in.Reason}, nil); err != nil {
		return "", err
	}
	return s.dice("Cuenta @") + handle + s.dice(" suspendida."), nil
}
