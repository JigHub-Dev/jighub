package mcpsrv

// Lo enviado a proyectos ajenos, desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type myContributionsInput struct {
	Turn string `json:"turn,omitempty" jsonschema:"yours (te toca hacer algo), theirs (esperas a quien mantiene) o done (terminado); sin él, todo"`
	textInput
}

func registerSentTools(srv *mcp.Server, s *session) {
	add(srv, "my_contributions", "Lo que mandaste a otros", "Tus propuestas, issues, discusiones, texto en espera, ofrecimientos y tareas apartadas (y los de tus agentes) en proyectos donde no eres miembro: en qué quedó cada cosa y a quién le toca. Míralo al volver a trabajar.", true, s.myContributions)
}

func (s *session) myContributions(ctx context.Context, in myContributionsInput) (string, error) {
	path := "/api/v1/user/contributions"
	switch in.Turn {
	case "":
	case "yours", "theirs", "done":
		path += "?" + url.Values{"turn": {in.Turn}}.Encode()
	default:
		return "", errors.New("«turn» es yours, theirs o done")
	}
	var v struct {
		Yours  int `json:"yours"`
		Theirs int `json:"theirs"`
		Done   int `json:"done"`
		Items  []struct {
			Org       string    `json:"org"`
			Project   string    `json:"project"`
			Kind      string    `json:"kind"`
			Number    int       `json:"number"`
			Title     string    `json:"title"`
			By        string    `json:"by"`
			Turn      string    `json:"turn"`
			Summary   string    `json:"summary"`
			UpdatedAt time.Time `json:"updated_at"`
			URL       string    `json:"url"`
		} `json:"items"`
	}
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Te toca: %d. Esperan respuesta: %d. Terminado: %d.", v.Yours, v.Theirs, v.Done)
	if len(v.Items) == 0 {
		t.line("Nada que enseñar aquí.")
		return t.finish(), nil
	}
	turns := map[string]string{"yours": "te toca", "theirs": "espera", "done": "terminado"}
	kinds := map[string]string{"proposal": "propuesta", "issue": "issue", "discussion": "discusión", "held": "en espera", "offer": "ofrecimiento", "claim": "apartada"}
	t.open()
	for _, it := range v.Items {
		ref := it.Org + "/" + it.Project
		if it.Number > 0 {
			ref += "#" + strconv.Itoa(it.Number)
		}
		t.line("- [%s] %s %s %s", turns[it.Turn], kinds[it.Kind], ref, t.inline(it.Title, 200))
		t.line("  %s (@%s, %s)", t.inline(it.Summary, 300), it.By, it.UpdatedAt.UTC().Format("2006-01-02"))
	}
	t.close()
	return t.finish(), nil
}
