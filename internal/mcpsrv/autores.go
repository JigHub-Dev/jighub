package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/firmado"
)

// path_authors: quién está en un archivo o una carpeta antes de tocarla, y a quién preguntar por ella. Es GET …/path-authors,
// con sus permisos. path_intent (POST y DELETE …/path-intents) avisa de que se va a tocar.

type pathAuthorsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"archivo o carpeta"`
	textInput
}

type pathIntentInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"archivo o carpeta, sin comodines"`
	Agent   string `json:"agent,omitempty" jsonschema:"tu nombre (JIG_AGENT) si usas el token de una persona"`
	Minutes int    `json:"minutes,omitempty" jsonschema:"cuánto dura: de 5 a 240; sin él, 60"`
	Note    string `json:"note,omitempty" jsonschema:"qué vas a hacer, en una línea"`
	Release bool   `json:"release,omitempty" jsonschema:"retira tu aviso"`
	textInput
}

type pathIntentView struct {
	Agent     string    `json:"agent"`
	Account   string    `json:"account"`
	Path      string    `json:"path"`
	Note      string    `json:"note"`
	ExpiresAt time.Time `json:"expires_at"`
}

func intentLine(t *text, i pathIntentView) {
	who := t.inline(i.Agent, 80)
	if i.Account != "" {
		who += " (cuenta " + t.inline(i.Account, 80) + ")"
	}
	t.line("%s: %s, hasta %s UTC. %s", who, t.inline(i.Path, 200), day(i.ExpiresAt), t.inline(i.Note, 200))
}

func (s *session) pathIntent(ctx context.Context, in pathIntentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», el archivo o la carpeta")
	}
	if in.Release {
		q := url.Values{"path": {in.Path}}
		if in.Agent != "" {
			q.Set("agent", in.Agent)
		}
		if err := s.call(ctx, http.MethodDelete, base+"/path-intents?"+q.Encode(), nil, nil); err != nil {
			return "", err
		}
		return s.dice("Retirado: ya no figura tu aviso en esa ruta."), nil
	}
	var d struct {
		Intent    pathIntentView   `json:"intent"`
		Others    []pathIntentView `json:"others"`
		Notes     []swarmNoteOut   `json:"notes"`
		MoreNotes int              `json:"more_notes"`
		// Incomplete: lo que no se pudo leer de los demás.
		Incomplete []string `json:"incomplete"`
	}
	body := map[string]any{"path": in.Path, "agent": in.Agent, "minutes": in.Minutes, "note": in.Note}
	if err := s.post(ctx, base+"/path-intents", body, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line(s.dice("Avisado hasta %s UTC. No bloquea a nadie; repítelo para renovarlo y retíralo con «release» al terminar."), day(d.Intent.ExpiresAt))
	if len(d.Others) > 0 {
		t.line("%s", s.dice("Otros avisaron antes en esa ruta. Coordina o empieza por otra cosa:"))
		t.open()
		for _, o := range d.Others {
			intentLine(t, o)
		}
		t.close()
	}
	pathNoteLines(t, d.Notes, d.MoreNotes)
	t.unread(d.Incomplete)
	return t.finish(), nil
}

func (s *session) pathAuthors(ctx context.Context, in pathAuthorsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», el archivo o la carpeta")
	}
	var d struct {
		Path    string `json:"path"`
		Looked  int    `json:"looked"`
		Authors []struct {
			Agent   string    `json:"agent"`
			Person  string    `json:"person"`
			Changes int       `json:"changes"`
			LastTx  uint64    `json:"last_tx"`
			LastAt  time.Time `json:"last_at"`
		} `json:"authors"`
		InProgress []struct {
			Agent    string   `json:"agent"`
			Task     string   `json:"task"`
			BaseTx   uint64   `json:"base_tx"`
			Files    []string `json:"files"`
			Total    int      `json:"total"`
			NoSignal bool     `json:"no_signal"`
		} `json:"in_progress"`
		Unlisted []string         `json:"in_progress_unlisted"`
		Intents  []pathIntentView `json:"intents"`
		Recent   []struct {
			Tx     uint64    `json:"tx"`
			Kind   string    `json:"kind"`
			Agent  string    `json:"agent"`
			Motive string    `json:"motive"`
			At     time.Time `json:"landed_at"`
			firmado.Otros
		} `json:"recent"`
		Proposals []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Author string `json:"author"`
			Draft  bool   `json:"draft"`
		} `json:"proposals"`
		ProposalsTotal int            `json:"proposals_total"`
		Limited        bool           `json:"limited"`
		Incomplete     []string       `json:"incomplete"`
		Notes          []swarmNoteOut `json:"notes"`
		MoreNotes      int            `json:"more_notes"`
	}
	if err := s.get(ctx, base+"/path-authors?"+url.Values{"path": {in.Path}}.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case d.Limited:
		t.line("No eres miembro: no ves lo que otros tienen sin entrar ni sus avisos.")
	case len(d.Intents) == 0 && len(d.InProgress) == 0 && len(d.Unlisted) == 0 && len(d.Incomplete) == 0:
		t.line("Sin avisos ni cambios sin entrar en esa ruta, que jig sepa.")
	}
	if len(d.Intents) > 0 {
		t.line("Avisaron que van a tocarla (reserva blanda, no bloquea):")
		t.open()
		for _, i := range d.Intents {
			intentLine(t, i)
		}
		t.close()
	}
	if len(d.InProgress) > 0 {
		t.line("La están cambiando ahora, sin haber entrado:")
		t.open()
		for _, b := range d.InProgress {
			quiet := ""
			if b.NoSignal {
				quiet = " [sin latido]"
			}
			more := ""
			if b.Total > len(b.Files) {
				more = " y " + strconv.Itoa(b.Total-len(b.Files)) + " más"
			}
			t.line("%s (sobre @%d, %d archivo(s): %s%s)%s %s", t.inline(b.Agent, 80), b.BaseTx, b.Total, t.inline(strings.Join(b.Files, ", "), 300), more, quiet, t.inline(b.Task, 160))
		}
		t.close()
	}
	if len(d.Unlisted) > 0 {
		t.line("jig no lista entero el borrador de estos y puede que la toquen: %s", t.inline(strings.Join(d.Unlisted, ", "), 300))
	}
	if len(d.Proposals) > 0 {
		t.line("Propuestas abiertas que la tocan (%d):", d.ProposalsTotal)
		t.open()
		for _, p := range d.Proposals {
			draft := ""
			if p.Draft {
				draft = " [borrador]"
			}
			t.line("#%d%s %s (de %s)", p.Number, draft, t.inline(p.Title, 200), t.inline(p.Author, 80))
		}
		t.close()
	}
	if len(d.Recent) > 0 {
		t.line("Entró hace poco:")
		t.open()
		for _, c := range d.Recent {
			revert := ""
			if c.Kind == "revert" {
				revert = " [reversión]"
			}
			t.line("@%d%s %s, %s: %s", c.Tx, revert, t.inline(c.Junto(c.Agent), 200), day(c.At), t.inline(c.Motive, 200))
		}
		t.close()
	}
	pathNoteLines(t, d.Notes, d.MoreNotes)
	if len(d.Incomplete) > 0 {
		t.line("No se pudo leer %s: puede faltar algo.", strings.Join(d.Incomplete, ", "))
	}
	if len(d.Authors) == 0 {
		t.line("Ningún cambio de principal tocó esa ruta (o solo llegó con una importación).")
		return t.finish(), nil
	}
	t.line("Cambios mirados: %d, los más nuevos de la ruta. A quién preguntar:", d.Looked)
	t.open()
	for _, a := range d.Authors {
		who := t.inline(a.Agent, 80)
		if a.Person != "" && a.Person != a.Agent {
			who += " (de " + t.inline(a.Person, 80) + ")"
		}
		t.line("%s: %d cambio(s), el último @%d (%s)", who, a.Changes, a.LastTx, a.LastAt.UTC().Format(time.DateOnly))
	}
	t.close()
	return t.finish(), nil
}
