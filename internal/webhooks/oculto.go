package webhooks

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/store"
)

// Los datos de un evento llevan el texto de otra persona tal cual, y quien los recibe puede ser un agente. Como en la API,
// `hidden_text` avisa de que hay algo que la web no enseña.

// hiddenData mira los textos de una línea y el de un reparo (markdown). El de un comentario lo mira Hook, que lo tiene entero.
func hiddenData(data map[string]any) bool {
	if data["hidden_text"] == true {
		return true
	}
	lines := []any{data["title"], data["motive"], data["task"], data["summary"], data["reason"]}
	if subject, ok := data["subject"].(map[string]any); ok {
		lines = append(lines, subject["title"])
	}
	for _, v := range lines {
		s, _ := v.(string)
		if _, hidden := issues.VisibleLine(s); hidden {
			return true
		}
	}
	text, _ := data["text"].(string)
	return hiddenMarkdown(text)
}

// listening dice si algún webhook puede recibir algo del proyecto, para no pintar un comentario que nadie va a recibir. Sin
// saberlo, sí.
func (s *Service) listening(ctx context.Context, org, project uuid.UUID) bool {
	hooks, err := s.q.ListWebhooksForEvent(ctx, store.ListWebhooksForEventParams{OrgID: org, ProjectID: &project})
	return err != nil || len(hooks) > 0
}

func hiddenMarkdown(raw string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return issues.HiddenInMarkdown(ctx, raw)
}
