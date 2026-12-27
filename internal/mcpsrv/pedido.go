package mcpsrv

// El pedido: lo que entró desde una misma conversación (GET /auto-requests) o, si alguien lo usa así, un issue con sus
// sub-issues (GET /requests/{number}). Cada uno se da por visto con su POST …/seen y sus permisos.

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listRequestsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type getRequestInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del pedido (el de su issue)"`
	textInput
}

type seenChangeInput struct {
	Project string `json:"project,omitempty" jsonschema:"slug del proyecto del cambio, si no es el del pedido"`
	Tx      uint64 `json:"tx" jsonschema:"el @N, sin @"`
}

type markRequestSeenInput struct {
	Project string            `json:"project" jsonschema:"org/proyecto"`
	Number  int               `json:"number,omitempty" jsonschema:"número del pedido de un issue"`
	Change  uint64            `json:"change,omitempty" jsonschema:"en un pedido automático, cualquiera de sus @N (sin @), en vez de number"`
	Changes []seenChangeInput `json:"changes,omitempty" jsonschema:"solo estos, los que la persona llegó a ver; sin esto, todos"`
}

func registerRequests(srv *mcp.Server, s *session) {
	add(srv, "list_requests", "Pedidos del proyecto", "Lo que entró desde cada conversación, sin que nadie cree nada: título, sus @N con verificación y deshechos, y cuántos quedan por ver. El que se movió último primero.", true, s.listRequests)
	add(srv, "get_request", "Un pedido entero", "De un issue y sus sub-issues, de una vez: en qué va cada tarea, los @N con su verificación y los deshechos, quién trabaja, preguntas, gasto declarado y desde cuándo no se mueve.", true, s.getRequest)
	add(srv, "mark_request_seen", "Dar por visto un pedido", "Marca como vistos los cambios del pedido. No es un visto bueno: no aprueba nada (para eso, answer_review). Solo cuando tu persona lo pida, y con su token. Lo que entre después queda por ver.", false, s.markRequestSeen)
}

func requestPath(project string, number int) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return base + "/requests/" + strconv.Itoa(number), nil
}

func (s *session) listRequests(ctx context.Context, in listRequestsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Requests []struct {
			Change  uint64 `json:"change"`
			Title   string `json:"title"`
			LastAt  string `json:"last_at"`
			Total   int    `json:"changes_total"`
			Unseen  int    `json:"changes_unseen"`
			Changes []struct {
				Tx           uint64 `json:"tx"`
				Verification string `json:"verification"`
				RevertedBy   uint64 `json:"reverted_by"`
			} `json:"changes"`
			Left []requestFileMeta `json:"left"`
		} `json:"requests"`
		More      bool `json:"more"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, base+"/auto-requests", &out); err != nil {
		return "", err
	}
	if len(out.Requests) == 0 {
		return "No ha entrado nada todavía.", nil
	}
	t := newText(ctx, in.textInput)
	t.foreign(func() {
		for _, x := range out.Requests {
			t.line("%s", t.inline(x.Title, 200))
			t.line("  %d cambios, %d por ver, último %s", x.Total, x.Unseen, x.LastAt)
			list := make([]string, 0, len(x.Changes))
			for _, c := range x.Changes {
				l := "@" + strconv.FormatUint(c.Tx, 10) + " " + requestCheckNames[c.Verification]
				if c.RevertedBy != 0 {
					l += " por @" + strconv.FormatUint(c.RevertedBy, 10)
				}
				list = append(list, l)
			}
			t.line("  %s", strings.Join(list, ", "))
			for _, f := range x.Left {
				t.requestFile(f)
			}
		}
	})
	if out.More || out.Truncated {
		t.line("Hay más antiguos que no salen aquí.")
	}
	return t.finish(), nil
}

type requestTaskRef struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
}

func (r requestTaskRef) String() string { return r.Project + "#" + strconv.Itoa(r.Number) }

var requestStateNames = map[string]string{
	"pending": "sin empezar", "in_progress": "en marcha", "stuck": "atascada", "waiting_person": "espera a una persona", "done": "hecha", "discarded": "descartada",
}

var requestWhyNames = map[string]string{
	"question": "hay una pregunta sin contestar", "exhausted": "agotó sus intentos", "changed": "su texto cambió", "not_closed": "un cambio no pudo cerrarla",
	"says_stuck": "quien la tiene dice que está atascado", "blocked_outside": "la bloquea algo de fuera del pedido", "paused": "el reparto está en pausa",
	"no_agent": "ningún agente puede tomarla", "awaiting_tests": "esperando las pruebas", "blocked": "espera a otra tarea",
	"concern": "tiene un reparo abierto", "proposal": "hay una propuesta sin unir",
}

var requestCheckNames = map[string]string{
	"green": "probado en verde", "pending": "sin probar aún", "suspect": "sospechoso de un rojo", "reverted": "deshecho", "off": "el proyecto no prueba",
	"declared": "subido desde otro jig, sin probar aquí", "unknown": "no se pudo saber",
}

func (s *session) getRequest(ctx context.Context, in getRequestInput) (string, error) {
	path, err := requestPath(in.Project, in.Number)
	if err != nil {
		return "", err
	}
	var out struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Asked  string `json:"asked"`
		Status string `json:"status"`
		Last   string `json:"last_moved_at"`
		Counts struct {
			Total      int `json:"total"`
			Done       int `json:"done"`
			InProgress int `json:"in_progress"`
			Stuck      int `json:"stuck"`
			Waiting    int `json:"waiting_person"`
			Pending    int `json:"pending"`
			Discarded  int `json:"discarded"`
		} `json:"counts"`
		Tasks []struct {
			requestTaskRef
			Title string `json:"title"`
			State string `json:"state"`
			Why   string `json:"why"`
			Agent string `json:"agent"`
			Line  string `json:"line"`
		} `json:"tasks"`
		Changes []struct {
			Project      string `json:"project"`
			Tx           uint64 `json:"tx"`
			Agent        string `json:"agent"`
			Motive       string `json:"motive"`
			Verification string `json:"verification"`
			RevertedBy   uint64 `json:"reverted_by"`
			Shared       bool   `json:"also_outside_request"`
			Seen         bool   `json:"seen"`
			Concern      bool   `json:"open_concern"`
		} `json:"changes"`
		Proposals []struct {
			requestTaskRef
			Title string           `json:"title"`
			Tasks []requestTaskRef `json:"tasks"`
		} `json:"proposals"`
		Unseen  int  `json:"changes_unseen"`
		Member  bool `json:"member"`
		Working []struct {
			requestTaskRef
			Agent string `json:"agent"`
			Line  string `json:"line"`
			Stuck bool   `json:"stuck"`
		} `json:"working"`
		Questions []struct {
			requestTaskRef
			ID      string   `json:"id"`
			Agent   string   `json:"agent"`
			Text    string   `json:"text"`
			Options []string `json:"options"`
		} `json:"questions"`
		Spend *struct {
			Tokens  int64 `json:"tokens"`
			Without int   `json:"changes_without_tokens"`
		} `json:"spend"`
		Truncated  bool              `json:"truncated"`
		Incomplete []string          `json:"incomplete"`
		Left       []requestFileMeta `json:"left"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	// El estado de la prueba; si no se puede leer, el pedido sale sin esa línea.
	var proof requestProof
	proved := s.get(ctx, path+"/proof", &proof) == nil
	t := newText(ctx, in.textInput)
	c := out.Counts
	t.line("Pedido #%d: %s. Tareas: %d; hechas %d, en marcha %d, atascadas %d, esperan a una persona %d, sin empezar %d, descartadas %d.",
		out.Number, requestStateNames[out.Status], c.Total, c.Done, c.InProgress, c.Stuck, c.Waiting, c.Pending, c.Discarded)
	if out.Last != "" {
		t.line("Último movimiento: %s", out.Last)
	}
	t.foreign(func() {
		t.line("%s", t.inline(out.Title, 200))
		t.markdown(out.Asked, 2000)
		for _, x := range out.Tasks {
			l := x.String() + " " + t.inline(x.Title, 200) + " · " + requestStateNames[x.State]
			if why := requestWhyNames[x.Why]; why != "" {
				l += " (" + why + ")"
			}
			if x.Agent != "" {
				l += " · " + t.inline(x.Agent, 80)
			}
			if x.Line != "" {
				l += ": " + t.inline(x.Line, 200)
			}
			t.line("%s", l)
		}
		if len(out.Changes) > 0 {
			t.line("Cambios (%d, %d por ver):", len(out.Changes), out.Unseen)
		}
		for _, x := range out.Changes {
			l := strings.TrimSpace(x.Project+" @"+strconv.FormatUint(x.Tx, 10)) + " " + t.inline(x.Motive, 200) + " · " + t.inline(x.Agent, 80) + " · " + requestCheckNames[x.Verification]
			if x.RevertedBy != 0 {
				l += " por @" + strconv.FormatUint(x.RevertedBy, 10)
			}
			if x.Concern {
				l += " · con un reparo abierto"
			}
			if x.Shared {
				l += " · también de algo fuera del pedido"
			}
			if !x.Seen {
				l += " · por ver"
			}
			t.line("%s", l)
		}
		for _, o := range out.Proposals {
			fixes := make([]string, 0, len(o.Tasks))
			for _, r := range o.Tasks {
				fixes = append(fixes, r.String())
			}
			t.line("Propuesta sin unir %s: %s · dice arreglar %s", o.String(), t.inline(o.Title, 200), strings.Join(fixes, ", "))
		}
		for _, x := range out.Working {
			l := "Trabaja en " + x.String() + ": " + t.inline(x.Agent, 80)
			if x.Stuck {
				l += " (atascado)"
			}
			if x.Line != "" {
				l += ": " + t.inline(x.Line, 200)
			}
			t.line("%s", l)
		}
		for _, q := range out.Questions {
			l := "Pregunta " + q.ID + " en " + q.String() + " de " + t.inline(q.Agent, 80) + ": " + t.inline(q.Text, 600)
			if len(q.Options) > 0 {
				l += " [" + t.inline(strings.Join(q.Options, " | "), 300) + "]"
			}
			t.line("%s", l)
		}
		if len(out.Left) > 0 {
			t.line("Lo que te dejaron (read_request_file):")
		}
		for _, f := range out.Left {
			t.requestFile(f)
		}
	})
	switch {
	case !proved:
	case proof.State == "none":
		t.line("Sin prueba: se deja con leave_request_proof.")
	default:
		t.line("%s (read_request_proof)", proof.summary())
	}
	switch {
	case !out.Member:
		t.line("Quién trabaja, las preguntas y el gasto solo los ven los miembros.")
	case out.Spend != nil:
		t.line("Gasto declarado: %d tokens; cambios sin declararlo: %d.", out.Spend.Tokens, out.Spend.Without)
	}
	if out.Truncated {
		t.line("Hay más de lo que se lee de una vez: la lista se queda corta.")
	}
	if len(out.Incomplete) > 0 {
		t.line("No se pudo leer de jig: %s.", strings.Join(out.Incomplete, ", "))
	}
	return t.finish(), nil
}

func (s *session) markRequestSeen(ctx context.Context, in markRequestSeenInput) (string, error) {
	path, err := requestPath(in.Project, in.Number)
	if in.Change != 0 {
		var base string
		base, err = projectPath(in.Project)
		path = base + "/auto-requests/" + strconv.FormatUint(in.Change, 10)
	} else if in.Number == 0 {
		return "", errors.New("di number (pedido de un issue) o change (un @N de un pedido automático)")
	}
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Changes != nil {
		body["changes"] = in.Changes
	}
	var out struct {
		Seen   int `json:"seen"`
		Unseen int `json:"changes_unseen"`
	}
	if err := s.post(ctx, path+"/seen", body, &out); err != nil {
		return "", err
	}
	return s.dice("Vistos ") + strconv.Itoa(out.Seen) + s.dice(" cambios; quedan por ver ") + strconv.Itoa(out.Unseen) + ".", nil
}
