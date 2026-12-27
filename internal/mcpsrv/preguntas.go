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
// responder: responde una persona en la web. «Si nadie contesta, haré esto» (if_no_answer) no es una respuesta ni una
// aprobación, y así se dice en cada salida.

// noApprovalNote acompaña a toda pregunta que venció con algo anunciado.
const noApprovalNote = "No es una aprobación ni la respuesta de una persona: lo que pida a una (zonas protegidas, retenidos, despliegues, topes, secretos) la sigue pidiendo."

type askQuestionInput struct {
	idemInput
	Project  string   `json:"project" jsonschema:"org/proyecto"`
	Question string   `json:"question" jsonschema:"texto corto, sin formato: qué necesitas que decidan"`
	Options  []string `json:"options,omitempty" jsonschema:"de 2 a 4 respuestas posibles, si las hay"`
	Blocked  bool     `json:"blocked,omitempty" jsonschema:"true si no puedes seguir sin la respuesta"`
	Issue    int      `json:"issue,omitempty" jsonschema:"número del issue al que se refiere"`
	Path     string   `json:"path,omitempty" jsonschema:"ruta del archivo al que se refiere"`
	Agent    string   `json:"agent,omitempty" jsonschema:"tu JIG_AGENT; con token de agente sobra"`
	// Los dos van aparte para que una pregunta de siempre no cambie.
	IfNoAnswer  string `json:"if_no_answer,omitempty" jsonschema:"qué harás si nadie contesta: algo reversible que no necesite permiso (hasta 500 caracteres)"`
	WaitMinutes int    `json:"wait_minutes,omitempty" jsonschema:"cuántos minutos esperas antes de seguir con if_no_answer (5 o más; sin él, el plazo del proyecto)"`
}

type questionInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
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
	URL        string    `json:"url"`
	IfNoAnswer string    `json:"if_no_answer"`
}

func questionPath(project, id string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	q, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return "", errors.New("«id» es el que devolvió ask_question (también lo enseñan list_questions y my_status)")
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
	if in.IfNoAnswer != "" || in.WaitMinutes != 0 {
		body["if_no_answer"], body["wait_minutes"] = in.IfNoAnswer, in.WaitMinutes
	}
	if err := s.post(ctx, base+"/questions", body, &got); err != nil {
		return "", err
	}
	said := fmt.Sprintf("Pregunta %s anotada: se avisó a quien responde por ti. Recógela con get_answer dentro de %d segundos; caduca el %s. "+
		"No te quedes esperando conectado: si puedes, sigue con lo que no dependa de ella.",
		got.ID, got.RetryAfter, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"))
	if got.IfNoAnswer != "" {
		said += "\nSi nadie contesta para entonces, puedes seguir con lo que anunciaste; la persona lo verá y podrá corregirlo. " + noApprovalNote
	}
	if got.URL != "" {
		said += "\n" + oneLine(got.URL, 300)
	}
	return said, nil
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
		if got.IfNoAnswer == "" {
			return "La pregunta caducó sin respuesta. Si todavía la necesitas, hazla de nuevo.", nil
		}
		said := "Sin respuesta, siguió con lo anunciado. Anunciaste: «" + oneLine(got.IfNoAnswer, 500) + "».\n" + noApprovalNote
		if got.Answer != "" {
			by := "una persona que ya no está"
			if got.AnsweredBy != "" {
				by = "@" + got.AnsweredBy + " (persona)"
			}
			said += "\n\nDespués la corrigió " + by + ":\n\n" + got.Answer
		}
		return said, nil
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
	return s.dice("Pregunta retirada."), nil
}
