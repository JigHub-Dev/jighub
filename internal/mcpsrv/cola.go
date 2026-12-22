package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// La cola de trabajo para agentes: tomar el siguiente y renovar o soltar lo tomado. Todo lo decide /api/v1.

type takeIssueInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Agent   string `json:"agent,omitempty" jsonschema:"el nombre que usas en JIG_AGENT; con un token de agente sobra"`
}

func (s *session) takeIssue(ctx context.Context, in takeIssueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var got struct {
		Taken     bool       `json:"taken"`
		Number    int        `json:"number"`
		Agent     string     `json:"agent"`
		ExpiresAt *time.Time `json:"expires_at"`
		Brief     string     `json:"brief"`
	}
	if err := s.post(ctx, base+"/queue/next", map[string]any{"agent": in.Agent}, &got); err != nil {
		return "", err
	}
	if !got.Taken || got.ExpiresAt == nil {
		return "No hay ningún issue en la cola que puedas tomar ahora.", nil
	}
	// El encargo ya trae lo escrito por otras personas entre sus marcas (issues.Brief).
	return fmt.Sprintf("Tomaste el issue #%d como %s. Es tuyo hasta %s: renueva con queue_update si necesitas más, o suéltalo si no puedes.\n\n%s",
		got.Number, got.Agent, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"), got.Brief), nil
}

type queueUpdateInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue tomado"`
	Action  string `json:"action" jsonschema:"renew o release"`
	Agent   string `json:"agent,omitempty" jsonschema:"el nombre con que lo tomaste; con un token de agente sobra"`
	Reason  string `json:"reason,omitempty" jsonschema:"para release: por qué lo sueltas, en pocas palabras"`
}

func (s *session) queueUpdate(ctx context.Context, in queueUpdateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := fmt.Sprintf("%s/issues/%d/queue/", base, in.Number)
	switch in.Action {
	case "renew":
		var got struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := s.post(ctx, path+"renew", map[string]any{"agent": in.Agent}, &got); err != nil {
			return "", err
		}
		return fmt.Sprintf("Plazo renovado: #%d es tuyo hasta %s.", in.Number, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")), nil
	case "release":
		// Sin nombre, a una persona que gestiona issues la API le deja soltar lo de cualquiera: un agente no hace eso.
		if in.Agent == "" && s.c.pr.Actor.Kind != "agent" {
			return "", errors.New("di en «agent» el nombre con que lo tomaste")
		}
		if err := s.post(ctx, path+"release", map[string]any{"agent": in.Agent, "reason": in.Reason}, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf("Soltaste #%d: vuelve a la cola.", in.Number), nil
	}
	return "", errors.New("«action» es renew o release")
}
