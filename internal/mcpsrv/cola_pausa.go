package mcpsrv

// queue_pause: dejar de repartir la cola de un proyecto sin cortar lo que ya está tomado, y volver a repartir (POST y DELETE
// …/queue/pause), como `jh cola pausar` y `jh cola reanudar`. Con plan, solo ese issue y lo que cuelga de él.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type queuePauseInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Reason  string `json:"reason,omitempty" jsonschema:"por qué, lo lee quien pida trabajo (hasta 200 caracteres)"`
	Resume  bool   `json:"resume,omitempty" jsonschema:"true para volver a repartir"`
	Plan    int    `json:"plan,omitempty" jsonschema:"número de un issue: pausa o reanuda solo ese plan (él y lo que cuelga), sin tocar el resto"`
}

func registerQueuePause(srv *mcp.Server, s *session) {
	add(srv, "queue_pause", "Pausar o reanudar el reparto", "Deja de repartir la cola de un proyecto: nadie toma más y lo tomado se termina y se entra (para cortar también eso, halt_agents). Con plan, solo ese issue y sus sub-issues. Con resume vuelve a repartir. Solo con el token de una persona que hace triaje.", false, s.queuePause)
}

func (s *session) queuePause(ctx context.Context, in queuePauseInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Resume {
		path := base + "/queue/pause"
		if in.Plan > 0 {
			path += "?plan=" + strconv.Itoa(in.Plan)
		}
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		if in.Plan > 0 {
			return s.dice("El plan #") + strconv.Itoa(in.Plan) + s.dice(" vuelve a repartirse."), nil
		}
		return s.dice("La cola vuelve a repartir."), nil
	}
	body := map[string]any{"reason": in.Reason}
	if in.Plan > 0 {
		body["plan"] = in.Plan
	}
	if err := s.post(ctx, base+"/queue/pause", body, nil); err != nil {
		return "", err
	}
	if in.Plan > 0 {
		return s.dice("Plan #") + strconv.Itoa(in.Plan) + s.dice(" en pausa: nadie toma más tareas suyas y el resto de la cola sigue. Lo ya tomado sigue su curso (plan_progress dice quién tiene qué); resume=true con el mismo plan lo reanuda."), nil
	}
	return s.dice("Reparto pausado: nadie toma más de esta cola. Lo ya tomado sigue su curso (list_queue dice quién tiene qué); resume=true vuelve a repartir."), nil
}
