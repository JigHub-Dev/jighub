package mcpsrv

// queue_pause: dejar de repartir la cola de un proyecto sin cortar lo que ya está tomado, y volver a repartir (POST y DELETE
// …/queue/pause), como `jh cola pausar` y `jh cola reanudar`.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type queuePauseInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Reason  string `json:"reason,omitempty" jsonschema:"por qué, lo lee quien pida trabajo (hasta 200 caracteres)"`
	Resume  bool   `json:"resume,omitempty" jsonschema:"true para volver a repartir"`
}

func registerQueuePause(srv *mcp.Server, s *session) {
	add(srv, "queue_pause", "Pausar o reanudar el reparto", "Deja de repartir la cola de un proyecto: nadie toma más y lo tomado se termina y se entra (para cortar también eso, halt_agents). Con resume vuelve a repartir. Solo con el token de una persona que hace triaje.", false, s.queuePause)
}

func (s *session) queuePause(ctx context.Context, in queuePauseInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Resume {
		if err := s.call(ctx, http.MethodDelete, base+"/queue/pause", nil, nil); err != nil {
			return "", err
		}
		return "La cola vuelve a repartir.", nil
	}
	if err := s.post(ctx, base+"/queue/pause", map[string]any{"reason": in.Reason}, nil); err != nil {
		return "", err
	}
	return "Reparto pausado: nadie toma más de esta cola. Lo ya tomado sigue su curso (list_queue dice quién tiene qué); resume=true vuelve a repartir.", nil
}
