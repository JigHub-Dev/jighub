package mcpsrv

// «Qué espera por mí»: GET /api/v1/user/waiting, con sus permisos. Cada respuesta dice con qué herramienta de aquí se da, o que
// se da en la web; lo único que se escribe aquí es dejar algo para después. Preguntas, títulos y nombres son texto ajeno.

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type waitingInput struct {
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántas traer: 50 sin decirlo, 200 como mucho"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"el que dio la respuesta anterior, para seguir"`
	Project string `json:"project,omitempty" jsonschema:"solo las de un proyecto, org/proyecto"`
	Kind    string `json:"kind,omitempty" jsonschema:"solo un tipo, como lo dice cada cosa: pregunta, aprobacion, pedida…"`
	Snoozed bool   `json:"snoozed,omitempty" jsonschema:"las que se dejaron para después, en vez de las demás"`
	Summary bool   `json:"summary,omitempty" jsonschema:"solo cuánto espera, sin la lista"`
	textInput
}

type snoozeWaitingInput struct {
	Ref   string `json:"ref" jsonschema:"el ref de la cosa, como lo da waiting_for_me"`
	Until string `json:"until,omitempty" jsonschema:"1h, manana, semana o una fecha RFC 3339; vacío la trae de vuelta"`
}

func registerWaiting(srv *mcp.Server, s *session) {
	add(srv, "waiting_for_me", "Qué espera por mí", "Todo lo que pide respuesta a la persona, una vez cada cosa: primero lo que tiene a alguien parado. De cada una, qué se pide, de qué pedido es, desde cuándo, qué pasa si no se contesta y con qué herramienta se contesta, si desde aquí se puede (lo demás, en la web: no lo hagas tú). Un agente solo ve lo suyo.", true, s.waitingForMe)
	add(srv, "snooze_waiting", "Dejar para después", "Deja para después una cosa de waiting_for_me, o la trae de vuelta (until vacío). Vuelve sola a su hora, o antes si empieza a tener a alguien parado. Es de la persona: con un token de agente se niega.", false, s.snoozeWaiting)
}

func (s *session) snoozeWaiting(ctx context.Context, in snoozeWaitingInput) (string, error) {
	var d struct {
		SnoozedUntil string `json:"snoozed_until"`
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/user/waiting/snooze", map[string]any{"ref": in.Ref, "until": in.Until}, &d); err != nil {
		return "", err
	}
	if d.SnoozedUntil == "" {
		return s.dice("De vuelta en la lista."), nil
	}
	return s.dice("Para después: vuelve el ") + d.SnoozedUntil + ".", nil
}

type waitingList struct {
	Items []struct {
		Ref     string `json:"ref"`
		Kind    string `json:"kind"`
		Org     string `json:"org"`
		Project string `json:"project"`
		Ask     string `json:"ask"`
		Request *struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
			Change  uint64 `json:"change"`
			Title   string `json:"title"`
		} `json:"request"`
		Since   string `json:"since"`
		Unless  string `json:"if_unanswered"`
		Stopped bool   `json:"stopped"`
		URL     string `json:"url"`
		Answers []struct {
			ID    string         `json:"id"`
			Tool  string         `json:"mcp_tool"`
			Body  map[string]any `json:"body"`
			Path  string         `json:"path"`
			Needs []string       `json:"needs"`
		} `json:"answers"`
	} `json:"items"`
	Total          int            `json:"total"`
	Stopped        int            `json:"stopped"`
	Counts         map[string]int `json:"counts"`
	Snoozed        int            `json:"snoozed"`
	SnoozedStopped int            `json:"snoozed_stopped"`
	Left           int            `json:"left"`
	NextCursor     *string        `json:"next_cursor"`
	Truncated      bool           `json:"truncated"`
	Incomplete     bool           `json:"incomplete"`
}

// waitingArgs son los argumentos de la herramienta que da una respuesta, salvo lo que ha de poner quien contesta.
func waitingArgs(tool, project, path string, body map[string]any) string {
	out := []string{"project=" + project}
	u, err := url.Parse(path)
	if err != nil {
		return strings.Join(out, " ")
	}
	part := strings.Split(strings.Trim(u.Path, "/"), "/")
	// after es el trozo de la ruta que sigue a name.
	after := func(name string) string {
		for i, p := range part {
			if p == name && i+1 < len(part) {
				return part[i+1]
			}
		}
		return ""
	}
	switch tool {
	case "review_proposal":
		out = append(out, "proposal="+after("proposals"))
		if v, ok := body["version"].(float64); ok {
			out = append(out, "version="+strconv.Itoa(int(v)))
		}
		if v, ok := body["verdict"].(string); ok {
			out = append(out, "verdict="+v)
		}
	case "answer_review":
		out = append(out, "change="+after("changes"))
		if v, ok := body["state"].(string); ok {
			out = append(out, "verdict="+v)
		}
	case "decline_review":
		for _, k := range []string{"proposal", "change"} {
			if v := u.Query().Get(k); v != "" {
				out = append(out, k+"="+v)
			}
		}
	case "comment":
		out = append(out, "proposal="+after("proposals"))
	case "queue_pause":
		out = append(out, "resume=true")
	case "queue_retry":
		if list, ok := body["numbers"].([]any); ok && len(list) == 1 {
			if v, ok := list[0].(float64); ok {
				out = append(out, "numbers=["+strconv.Itoa(int(v))+"]")
			}
		}
	case "update_incident":
		out = append(out, "id="+after("incidents"), "action=claim")
	case "queue_update":
		action := "remove"
		if part[len(part)-1] == "cap" {
			action = "cap"
		}
		out = append(out, "number="+after("issues"), "action="+action)
	case "answer_help_offer":
		out = append(out, "id="+after("help-offers"))
		if v, ok := body["decision"].(string); ok {
			out = append(out, "decision="+v)
		}
	case "wiki_suggestion_resolve":
		out = append(out, "number="+after("suggestions"), "accept="+strconv.FormatBool(part[len(part)-1] == "accept"))
	}
	return strings.Join(out, " ")
}

func (s *session) waitingForMe(ctx context.Context, in waitingInput) (string, error) {
	q := url.Values{}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.Project != "" {
		q.Set("project", in.Project)
	}
	if in.Kind != "" {
		q.Set("kind", in.Kind)
	}
	if in.Snoozed {
		q.Set("snoozed", "true")
	}
	if in.Summary {
		q.Set("summary", "true")
	}
	path := "/api/v1/user/waiting"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var d waitingList
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case in.Snoozed:
		t.line("Para después: %d, con alguien parado %d.", d.Total, d.Stopped)
	case d.Total == 0:
		t.line("No hay nada esperando por ti.")
	default:
		t.line("Esperan por ti: %d, con alguien parado %d.", d.Total, d.Stopped)
	}
	if in.Summary {
		for _, k := range slices.Sorted(maps.Keys(d.Counts)) {
			if d.Counts[k] > 0 {
				t.line("%s: %d", k, d.Counts[k])
			}
		}
	}
	if d.Snoozed > 0 && !in.Snoozed {
		t.line("Dejadas para después: %d, con alguien parado %d (snoozed=true las enseña).", d.Snoozed, d.SnoozedStopped)
	}
	if len(d.Items) > 0 {
		t.foreign(func() {
			for i, it := range d.Items {
				where := "tu cuenta"
				project := ""
				if it.Project != "" {
					project = it.Org + "/" + it.Project
					where = project
				}
				stopped := ""
				if it.Stopped {
					stopped = " (parado)"
				}
				t.line("%d. %s, %s%s: %s", i+1, where, it.Kind, stopped, t.inline(it.Ask, 300))
				if q := it.Request; q != nil {
					// «#N» es un issue; «@N», un pedido automático, como los toman get_request y mark_request_seen.
					cual := "#" + strconv.Itoa(q.Number)
					if q.Number == 0 {
						cual = "@" + strconv.FormatUint(q.Change, 10)
					}
					if q.Project != project {
						cual = t.inline(q.Project, 120) + cual
					}
					t.line("Pedido %s: %s", cual, t.inline(q.Title, 120))
				}
				if it.Since != "" {
					t.line("Desde %s.", it.Since)
				}
				t.line("Si no contestas: %s", t.inline(it.Unless, 400))
				t.line("ref: %s", t.inline(it.Ref, 300))
				var here []string
				for _, a := range it.Answers {
					if a.Tool == "" {
						continue
					}
					line := a.ID + ": " + a.Tool + " " + t.inline(waitingArgs(a.Tool, project, a.Path, a.Body), 200)
					if len(a.Needs) > 0 {
						needs := strings.Join(a.Needs, ", ")
						if a.Tool == "answer_help_offer" {
							needs = "reply" // así se llama en la herramienta el `text` de la API
						}
						line += " (falta " + needs + ")"
					}
					here = append(here, line)
				}
				if len(here) > 0 {
					t.line("Contestar aquí: %s", strings.Join(here, "; "))
				} else {
					t.line("Se contesta en la web: %s", t.inline(it.URL, 300))
				}
			}
		})
	}
	if d.Left > 0 && d.NextCursor != nil {
		t.line("Quedan %d más: cursor=%s", d.Left, *d.NextCursor)
	}
	if d.Truncated {
		t.line("Hay más de lo que se cuenta: al resolver lo de arriba aparece el resto.")
	}
	if d.Incomplete {
		t.line("jig no contestó por algún proyecto: puede faltar algo.")
	}
	return t.finish(), nil
}
