package mcpsrv

// whats_new: las novedades de la versión, la misma página de /ayuda/novedades, para que un agente sepa qué puede hacer ahora.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type whatsNewIn struct {
	Offset int `json:"offset,omitempty" jsonschema:"desde qué carácter seguir leyendo"`
}

func registerWhatsNew(srv *mcp.Server, s *session) {
	add(srv, "whats_new", "Qué hay de nuevo en jighub", "Lo que trae la versión de jighub de esta instalación, por áreas: qué puedes hacer ahora que antes no, qué cambió de comportamiento y qué viene apagado.", true, s.whatsNew)
}

func (s *session) whatsNew(ctx context.Context, in whatsNewIn) (string, error) {
	return s.readHelp(ctx, helpReadIn{Page: "novedades", Offset: in.Offset})
}
