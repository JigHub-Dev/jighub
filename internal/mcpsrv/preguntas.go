package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Preguntas de los agentes: preguntar, recoger la respuesta y retirar. Todo lo decide /api/v1. No hay herramienta para
// responder: responde una persona en la web.

type askQuestionInput struct {
	Project  string   `json:"project" jsonschema:"organización/proyecto"`
	Question string   `json:"question" jsonschema:"texto corto, sin formato: qué necesitas que decidan"`
	Options  []string `json:"options,omitempty" jsonschema:"de 2 a 4 respuestas posibles, si las hay"`
	Blocked  bool     `json:"blocked,omitempty" jsonschema:"true si no puedes seguir sin la respuesta"`
	Issue    int      `json:"issue,omitempty" jsonschema:"número del issue al que se refiere"`
	Path     string   `json:"path,omitempty" jsonschema:"ruta del archivo al que se refiere"`
	Agent    string   `json:"agent,omitempty" jsonschema:"el nombre que usas en JIG_AGENT; con un token de agente sobra"`
}

type questionInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	ID      string `json:"id" jsonschema:"el que devolvió ask_question"`
	Agent   string `json:"agent,omitempty" jsonschema:"para retirar: el nombre con que preguntaste"`
}

type questionOut struct {
	ID         string    `json:"id"`
	State      string    `json:"state"`
	Answer     string    `json:"answer"`
	AnsweredBy string    `json:"answered_by"`
	ExpiresAt  time.Time `json:"expires_at"`
	RetryAfter int       `json:"retry_after_seconds"`
}

func questionPath(project, id string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	q, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return "", errors.New("«id» es el que devolvió ask_question")
	}
	return base + "/questions/" + q.String(), nil
}

func (s *session) askQuestion(ctx context.Context, in askQuestionInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var got questionOut
	body := map[string]any{"agent": in.Agent, "question": in.Question, "options": in.Options, "issue": in.Issue, "path": in.Path, "blocked": in.Blocked}
	if err := s.post(ctx, base+"/questions", body, &got); err != nil {
		return "", err
	}
	return fmt.Sprintf("Pregunta %s anotada: se avisó a quien responde por ti. Recógela con get_answer dentro de %d segundos; caduca el %s. "+
		"No te quedes esperando conectado: si puedes, sigue con lo que no dependa de ella.",
		got.ID, got.RetryAfter, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")), nil
}

func (s *session) getAnswer(ctx context.Context, in questionInput) (string, error) {
	path, err := questionPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	var got questionOut
	if err := s.get(ctx, path, &got); err != nil {
		return "", err
	}
	switch got.State {
	case "answered":
		by := "una persona que ya no está"
		if got.AnsweredBy != "" {
			by = "@" + got.AnsweredBy + " (persona)"
		}
		return "Respondió " + by + ":\n\n" + got.Answer, nil
	case "withdrawn":
		return "Esa pregunta se retiró: no habrá respuesta.", nil
	case "expired":
		return "La pregunta caducó sin respuesta. Si todavía la necesitas, hazla de nuevo.", nil
	}
	return fmt.Sprintf("Todavía sin respuesta. Vuelve a preguntar dentro de %d segundos.", got.RetryAfter), nil
}

func (s *session) withdrawQuestion(ctx context.Context, in questionInput) (string, error) {
	path, err := questionPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	if in.Agent != "" {
		path += "?agent=" + url.QueryEscape(in.Agent)
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return "Pregunta retirada.", nil
}
