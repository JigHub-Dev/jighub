package mcpsrv

// my_moderation: lo oculto o retirado de la cuenta, con el motivo, y en qué quedó lo que reportó. Solo lee; apelar es de
// personas. Todo lo decide /api/v1.

import (
	"context"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Los estados de /api/v1/user/takedowns y /user/reports, dichos.
var (
	estadoDeRetirada = map[string]string{"hidden": "oculto", "appealed": "apelación pendiente", "upheld": "se mantiene", "restored": "restaurado"}
	estadoDeReporte  = map[string]string{"open": "sin revisar", "actioned": "se actuó", "dismissed": "no se actuó"}
)

type myModerationInput struct {
	textInput
}

type takedownView struct {
	Kind       string    `json:"kind"`
	Target     string    `json:"target"`
	Project    string    `json:"project"`
	Subject    string    `json:"subject"`
	Discussion int       `json:"discussion"`
	Reason     string    `json:"reason"`
	State      string    `json:"state"`
	CreatedAt  time.Time `json:"created_at"`
	Appeal     string    `json:"appeal"`
	Response   string    `json:"response"`
}

type ownReportView struct {
	Kind      string    `json:"kind"`
	URL       string    `json:"url"`
	Reason    string    `json:"reason"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

func registerTakedowns(srv *mcp.Server, s *session) {
	add(srv, "my_moderation", "Lo tuyo oculto y tus reportes", "Lo que quien modera ocultó o retiró de tu cuenta, con el motivo y en qué quedó una apelación, y en qué quedaron tus reportes. No lleva el texto oculto. Apelar lo hace una persona en la web.", true, s.myModeration)
}

func (s *session) myModeration(ctx context.Context, in myModerationInput) (string, error) {
	var hidden []takedownView
	if err := s.get(ctx, "/api/v1/user/takedowns", &hidden); err != nil {
		return "", err
	}
	var reports []ownReportView
	if err := s.get(ctx, "/api/v1/user/reports", &reports); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Oculto o retirado: %d", len(hidden))
	if len(hidden) > 0 {
		t.open()
		for _, x := range hidden {
			where := x.Project
			if x.Subject != "" {
				where += " " + x.Subject
			}
			if x.Discussion > 0 {
				where += " discusión #" + strconv.Itoa(x.Discussion)
			}
			t.line("- %s %s %s (%s, %s)", x.Kind, x.Target, t.inline(where, 200), estadoDeRetirada[x.State], x.CreatedAt.UTC().Format("2006-01-02"))
			if x.Reason != "" {
				t.line("  motivo: %s", t.inline(x.Reason, 500))
			}
			if x.Appeal != "" {
				t.line("  apelación: %s", t.inline(x.Appeal, 1000))
			}
			if x.Response != "" {
				t.line("  respuesta: %s", t.inline(x.Response, 1000))
			}
		}
		t.close()
	}
	t.line("Tus reportes: %d", len(reports))
	if len(reports) > 0 {
		t.open()
		for _, x := range reports {
			t.line("- %s %s: %s (%s, %s)", x.Kind, t.inline(x.URL, 300), t.inline(x.Reason, 100), estadoDeReporte[x.State], x.CreatedAt.UTC().Format("2006-01-02"))
		}
		t.close()
	}
	return t.finish(), nil
}
