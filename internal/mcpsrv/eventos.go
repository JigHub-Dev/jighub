package mcpsrv

// `list_events`: lo que pasó desde el último cursor, lo de quien llama (GET /user/events) o lo de un proyecto (GET …/events),
// con los permisos de esas rutas. El cursor lo guarda el agente.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/avisoref"
)

type eventListInput struct {
	Project string   `json:"project,omitempty" jsonschema:"org/proyecto: todo lo que pasa en él; sin decirlo, solo tus avisos y menciones"`
	Cursor  string   `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Paths   []string `json:"paths,omitempty" jsonschema:"con project: solo lo que toca esas rutas (archivo, carpeta/ o patrón; hasta 10)"`
	FromNow bool     `json:"from_now,omitempty" jsonschema:"true, sin cursor: no devuelve nada y da el cursor de este momento"`
	Wait    int      `json:"wait_seconds,omitempty" jsonschema:"si no hay nada tras el cursor, aguarda hasta esos segundos (30 como mucho) a que lo haya"`
	textInput
}

func registerEvents(srv *mcp.Server, s *session) {
	add(srv, "list_events", "Qué ha pasado", "Lo nuevo desde tu último cursor: tus avisos o, con project, los eventos del proyecto. Guarda el cursor y pásalo la próxima vez. Para aguardar, wait_seconds en vez de preguntar en bucle.", true, s.listEvents)
}

func (s *session) listEvents(ctx context.Context, in eventListInput) (string, error) {
	path := "/api/v1/user/events"
	if in.Project != "" {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		path = base + "/events"
	} else if len(in.Paths) > 0 {
		return "", errors.New("«paths» va con «project»")
	}
	q := url.Values{"limit": {"50"}}
	for _, p := range in.Paths {
		q.Add("path", p)
	}
	switch {
	case in.Cursor != "" && in.FromNow:
		return "", errors.New("from_now es para empezar: no va con cursor")
	case in.Cursor != "":
		q.Set("cursor", in.Cursor)
	case in.FromNow:
		q.Set("start", "now")
	}
	if in.Wait < 0 {
		return "", errors.New("«wait_seconds» va de 0 a 30")
	}
	if in.Wait > 0 {
		q.Set("wait", strconv.Itoa(min(in.Wait, 30)))
		if s.req != nil { // si el cliente se va, la espera se corta aunque el SDK no cancele ctx
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(s.req, cancel)()
		}
	}
	// Un aviso y un evento de proyecto comparten casi todo; cada uno trae sus campos.
	var d page[struct {
		ID        json.RawMessage `json:"id"`
		Type      string          `json:"type"`
		Kind      string          `json:"kind"`
		State     string          `json:"state"`
		Actor     string          `json:"actor"`
		Tx        *int64          `json:"tx"`
		Title     string          `json:"title"`
		Body      string          `json:"body"`
		URL       string          `json:"url"`
		Project   string          `json:"project"`
		Count     int             `json:"count"`
		UpdatedAt *time.Time      `json:"updated_at"`
		CreatedAt *time.Time      `json:"created_at"`
		Data      struct {
			URL    string `json:"url"`
			Number int64  `json:"number"`
		} `json:"data"`
	}]
	if err := s.get(ctx, path+"?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Nada nuevo.")
	} else {
		t.open()
		for _, e := range d.Data {
			id := string(e.ID)
			if unquoted, err := strconv.Unquote(id); err == nil {
				id = unquoted
			}
			when, kind, link := e.CreatedAt, e.Type, e.Data.URL
			if e.Type == "" {
				when, kind, link = e.UpdatedAt, e.Kind, e.URL
			}
			head := "[" + t.inline(id, 40) + "] "
			if when != nil {
				head += when.UTC().Format(time.RFC3339) + " · "
			}
			// Con la llamada que lo abre sobran la dirección y el proyecto que ella ya dice.
			_, call := avisoref.Open(link)
			head += t.inline(kind, 60)
			if e.State != "" {
				head += " · " + t.inline(enClaro(e.State), 20)
			}
			if e.Project != "" && !strings.Contains(call, `project="`+e.Project+`"`) {
				head += " · " + t.inline(e.Project, 120)
			}
			if e.Actor != "" {
				head += " · @" + t.inline(e.Actor, 60)
			}
			if e.Data.Number > 0 {
				head += " · #" + strconv.FormatInt(e.Data.Number, 10)
			}
			if e.Tx != nil {
				head += " · @" + strconv.FormatInt(*e.Tx, 10)
			}
			if e.Count > 1 {
				head += " · x" + strconv.Itoa(e.Count)
			}
			t.line("%s · %s", head, t.inline(e.Title, 200))
			if e.Body != "" {
				t.line("  %s", t.inline(e.Body, 200))
			}
			where, said := eventAnchor(link, call)
			if link != "" && !said {
				t.line("  %s", t.inline(link, 300))
			}
			if where != "" {
				where = " " + t.inline(where, 100)
			}
			if call != "" {
				t.line("  Ábrelo: %s%s", t.inline(call, 300), where)
			}
		}
		t.close()
	}
	if d.Next != "" {
		t.line("Guarda el cursor para la próxima vez: cursor=%s", t.inline(d.Next, 200))
	}
	return t.finish(), nil
}

// eventAnchor dice si la llamada ya dice todo lo de la dirección y, si el ancla señala algo que ella no nombra (un comentario),
// cómo añadirlo. Con consulta (el tronco, por ejemplo) la llamada puede no decirlo todo: la dirección va.
func eventAnchor(link, call string) (where string, said bool) {
	u, err := url.Parse(link)
	if call == "" || err != nil || u.RawQuery != "" {
		return "", false
	}
	id := u.Fragment
	if _, rest, found := strings.Cut(id, "-"); found {
		id = rest
	}
	switch {
	case u.Fragment == "" || strings.Contains(call, id):
		return "", true
	case strings.HasPrefix(u.Fragment, "c-"):
		return "(comentario " + id + ")", true
	}
	return "(#" + u.Fragment + ")", true
}
