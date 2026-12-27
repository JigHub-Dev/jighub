package mcpsrv

// halt_agents: parar el enjambre de un proyecto, un agente o todos los de una persona (docs/diseno/PARAR-EL-ENJAMBRE.md). No hay
// herramienta para reanudar: eso es de una persona en la web.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type haltAgentsInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; para parar su enjambre"`
	Agent   string `json:"agent,omitempty" jsonschema:"para parar solo a ese agente tuyo; sin project ni agent: todos los tuyos"`
	Reason  string `json:"reason,omitempty" jsonschema:"motivo, hasta 300 caracteres"`
}

func registerHalt(srv *mcp.Server, s *session) {
	add(srv, "halt_agents", "Parar el enjambre", "Para agentes (siguen leyendo, pero no toman tareas, entran, proponen ni lanzan): con project los de ese proyecto, con agent solo ese, sin nada los que respondes. Solo una persona. Desde aquí no se reanuda.", false, s.haltAgents)
}

func (s *session) haltAgents(ctx context.Context, in haltAgentsInput) (string, error) {
	body := map[string]any{}
	if r := strings.TrimSpace(in.Reason); r != "" {
		body["reason"] = r
	}
	if agent := strings.TrimPrefix(strings.TrimSpace(in.Agent), "@"); agent != "" {
		if strings.TrimSpace(in.Project) != "" {
			return "", errors.New("di «project» (su enjambre) o «agent» (solo ese agente), no los dos")
		}
		var out struct {
			Handle string `json:"handle"`
		}
		if err := s.post(ctx, "/api/v1/agents/"+url.PathEscape(agent)+"/halt", body, &out); err != nil {
			return "", err
		}
		return fmt.Sprintf(s.dice("@%s está parado. Lo reanuda una persona en la web, en la página del agente."), out.Handle), nil
	}
	if strings.TrimSpace(in.Project) != "" {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		var out struct {
			Project string `json:"project"`
		}
		if err := s.post(ctx, base+"/swarm/halt", body, &out); err != nil {
			return "", err
		}
		return fmt.Sprintf(s.dice("Enjambre de %s parado. Lo reanuda una persona en la web."), out.Project), nil
	}
	var out struct {
		Halted []string `json:"halted"`
	}
	if err := s.post(ctx, "/api/v1/user/agents/halt", body, &out); err != nil {
		return "", err
	}
	if len(out.Halted) == 0 {
		return s.dice("Ningún agente nuevo que parar."), nil
	}
	return s.dice("Parados: ") + strings.Join(out.Halted, ", ") + s.dice(". Los reanuda una persona en la web."), nil
}
