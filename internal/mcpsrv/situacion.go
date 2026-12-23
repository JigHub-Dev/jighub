package mcpsrv

// my_standing: las sanciones de la cuenta en un proyecto y el bloqueo de su organización. Solo lee; apelar es de personas. Todo
// lo decide /api/v1.

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type myStandingInput struct {
	textInput
	Project string `json:"project" jsonschema:"organización/proyecto"`
}

type standingView struct {
	Conduct   string `json:"conduct_note"`
	Sanctions []struct {
		Step      string     `json:"step"`
		Note      string     `json:"note"`
		By        string     `json:"by"`
		At        time.Time  `json:"at"`
		ExpiresAt *time.Time `json:"expires_at"`
		State     string     `json:"state"`
		Lifted    string     `json:"lift_reason"`
		Appeal    *struct {
			State    string `json:"state"`
			Response string `json:"response"`
		} `json:"appeal"`
	} `json:"sanctions"`
	OrgBlock *struct {
		Reason string    `json:"reason"`
		At     time.Time `json:"at"`
	} `json:"org_block"`
	URL string `json:"url"`
}

func registerStanding(srv *mcp.Server, s *session) {
	add(srv, "my_standing", "Tu situación en un proyecto", "Tus sanciones en un proyecto y el bloqueo de su organización, con la nota que te dejaron. Úsala si no te deja escribir. Apelar lo hace una persona en la web.", true, s.myStanding)
}

func (s *session) myStanding(ctx context.Context, in myStandingInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v standingView
	if err := s.get(ctx, base+"/my-standing", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(v.Sanctions) == 0 && v.OrgBlock == nil {
		t.line("No tienes sanciones ni bloqueos aquí.")
		return t.finish(), nil
	}
	steps := map[string]string{"warning": "aviso", "limit": "límite", "block": "bloqueo"}
	states := map[string]string{"active": "vigente", "warning": "no corta nada", "expired": "vencida", "lifted": "levantada"}
	appeals := map[string]string{"open": "pendiente", "accepted": "aceptada", "rejected": "rechazada"}
	t.open()
	if b := v.OrgBlock; b != nil {
		t.line("La organización te bloqueó el %s: %s", b.At.UTC().Format("2006-01-02"), t.inline(b.Reason, 500))
	}
	for _, x := range v.Sanctions {
		until := ""
		if x.ExpiresAt != nil {
			until = ", hasta " + x.ExpiresAt.UTC().Format("2006-01-02 15:04")
		}
		t.line("- %s %s: %s%s (%s)", x.At.UTC().Format("2006-01-02"), steps[x.Step], states[x.State], until, t.inline(x.By, 80))
		if x.Note != "" {
			t.line("  nota: %s", t.inline(x.Note, 1000))
		}
		if x.Lifted != "" {
			t.line("  se levantó: %s", t.inline(x.Lifted, 500))
		}
		if a := x.Appeal; a != nil {
			t.line("  apelación %s %s", appeals[a.State], t.inline(a.Response, 1000))
		}
	}
	if v.Conduct != "" {
		t.line("Código de conducta: %s", t.inline(v.Conduct, 1000))
	}
	t.close()
	t.line("Apelar lo hace una persona: %s", v.URL)
	return t.finish(), nil
}
