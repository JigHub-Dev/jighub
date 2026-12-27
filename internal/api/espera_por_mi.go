package api

// GET /api/v1/user/waiting: todo lo que espera respuesta de quien lleva el token, una vez cada cosa y con lo que se puede
// contestar (internal/esperapormi). No escribe: cada respuesta es otra ruta de esta API o de la web. Lo único que se escribe
// aquí es dejar una cosa para después (PUT …/waiting/snooze).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/esperapormi"
	"jighub/internal/idioma"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

type waitingAnswerJSON struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// La ruta que la hace y lo que ya se sabe del cuerpo; `needs` son los campos que faltan.
	Method string         `json:"method,omitempty"`
	Path   string         `json:"path,omitempty"`
	Body   map[string]any `json:"body,omitempty"`
	Needs  []string       `json:"needs,omitempty"`
	JH     string         `json:"jh,omitempty"`
	Tool   string         `json:"mcp_tool,omitempty"`
	Web    *waitingForm   `json:"web_form,omitempty"`
	URL    string         `json:"url,omitempty"` // contestarlo en su página
}

type waitingForm struct {
	Action string            `json:"action"`
	Fields map[string]string `json:"fields,omitempty"`
	Needs  []string          `json:"needs,omitempty"`
}

// waitingPedido es un pedido: el de un issue (number) o uno automático (change, el @N de su primer cambio).
type waitingPedido struct {
	Project string `json:"project"` // org/proyecto del pedido, que puede no ser el de la cosa
	Number  int    `json:"number,omitempty"`
	Change  uint64 `json:"change,omitempty"`
	Title   string `json:"title"`
	URL     string `json:"url"` // la página del issue o, en uno automático, la de su primer @N
}

type waitingThingJSON struct {
	Ref     string              `json:"ref"`
	Kind    string              `json:"kind"`
	Org     string              `json:"org,omitempty"`
	Project string              `json:"project,omitempty"`
	Ask     string              `json:"ask"`
	Request *waitingPedido      `json:"request,omitempty"` // el pedido del que es; sin él, no consta ninguno
	Since   *time.Time          `json:"since,omitempty"`
	Unless  string              `json:"if_unanswered,omitempty"`
	Stopped bool                `json:"stopped"` // alguien o algo está parado hasta que se conteste
	URL     string              `json:"url"`
	Answers []waitingAnswerJSON `json:"answers"`
	// Solo en las pospuestas: hasta cuándo.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
}

type waitingJSON struct {
	Items      []waitingThingJSON `json:"items"`
	Total      int                `json:"total"`
	Stopped    int                `json:"stopped"`
	Counts     map[string]int     `json:"counts"`
	Left       int                `json:"left"` // las que quedan detrás de esta página
	NextCursor *string            `json:"next_cursor,omitempty"`
	Truncated  bool               `json:"truncated"`
	Incomplete bool               `json:"incomplete"`
	Skipped    int                `json:"skipped_projects,omitempty"`
	// Las dejadas para después, que no están en lo de arriba, y cuántas de ellas tienen a alguien parado.
	Snoozed        int `json:"snoozed"`
	SnoozedStopped int `json:"snoozed_stopped"`
}

// waitingSummaryJSON es lo de ?summary=true: cuánto espera, sin la lista.
type waitingSummaryJSON struct {
	Total          int            `json:"total"`
	Stopped        int            `json:"stopped"`
	Counts         map[string]int `json:"counts"`
	Snoozed        int            `json:"snoozed"`
	SnoozedStopped int            `json:"snoozed_stopped"`
	Truncated      bool           `json:"truncated"`
	Incomplete     bool           `json:"incomplete"`
}

type waitingSnooze struct {
	Ref string `json:"ref"`
	// «1h», «manana», «semana», una fecha RFC 3339 de aquí a un año, o vacío para traerla de vuelta.
	Until string `json:"until"`
}

type waitingSnoozed struct {
	Ref          string     `json:"ref"`
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
}

func (a *API) waitingService() esperapormi.Service {
	return esperapormi.Service{Service: porrevisar.Service{Q: a.d.Q, Props: a.prop.Props, Authz: a.d.Authz, JD: a.t.JD, Tasks: a.t.TaskRuns,
		Limits: a.agentLimits, Community: a.com.Com}, Cache: a.waiting}
}

// waitingProjects son los proyectos que c lee, y cómo se llama cada uno (org/proyecto). Sin su organización un proyecto no
// tiene dirección: no entra, como en la cola de revisión.
func (a *API) waitingProjects(ctx context.Context, c caller) ([]store.Project, map[uuid.UUID]string, error) {
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		return nil, nil, err
	}
	names := map[uuid.UUID]string{}
	var orgs []uuid.UUID
	for _, p := range visible {
		if !slices.Contains(orgs, p.OrgID) {
			orgs = append(orgs, p.OrgID)
		}
	}
	found := make([]string, len(orgs))
	reads := make([]func(context.Context) error, len(orgs))
	for i, id := range orgs {
		reads[i] = func(ctx context.Context) error {
			o, err := a.d.Q.GetOrg(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // una organización que no se ve no sale, como sus proyectos
			}
			found[i] = o.Slug
			return err // con otro fallo no se contesta «nada te espera»
		}
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, nil, err
	}
	shown := make([]store.Project, 0, len(visible))
	for _, p := range visible {
		if slug := found[slices.Index(orgs, p.OrgID)]; slug != "" {
			shown = append(shown, p)
			names[p.ID] = slug + "/" + p.Slug
		}
	}
	return shown, names, nil
}

// alreadyWaiting dice qué avisos ya salen en «lo que espera por mí» y no se repiten en la lista de avisos. La cuenta se pide
// solo si algún aviso puede salir allí; si no se puede leer salen todos: mejor repetido que perdido.
func (a *API) alreadyWaiting(ctx context.Context, c caller) func(esperapormi.Notice) bool {
	var sum *esperapormi.Summary
	return func(n esperapormi.Notice) bool {
		if !esperapormi.Coverable(n.Kind) {
			return false
		}
		if sum == nil {
			sum = &esperapormi.Summary{}
			shown, _, err := a.waitingProjects(ctx, c)
			if err == nil {
				var got esperapormi.Summary
				if got, err = a.waitingService().Summary(idioma.Con(ctx, "es"), c.actor, shown); err == nil {
					sum = &got
				}
			}
			if err != nil {
				slog.WarnContext(ctx, "api: no se pudo leer lo que espera; los avisos salen todos", "error", err)
			}
		}
		return sum.Covers(n)
	}
}

func failNotPerson(w http.ResponseWriter) {
	fail(w, http.StatusForbidden, "forbidden", "Dejar algo para después es de una persona: un agente no le esconde nada a la suya.")
}

// snoozeWaiting deja para después una cosa de lo que espera, o la trae de vuelta. Es de la persona: un agente no le esconde
// nada a la suya.
func (a *API) snoozeWaiting(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	if !c.actor.IsHuman() {
		failNotPerson(w)
		return
	}
	var in waitingSnooze
	if !readJSON(w, r, &in) {
		return
	}
	var until time.Time
	if in.Until != "" {
		at, good := snoozeUntil(in.Until, time.Now())
		if !good {
			fail(w, http.StatusUnprocessableEntity, "invalid", "until es «1h», «manana», «semana», una fecha RFC 3339 de aquí a un año, o vacío para traerla de vuelta.")
			return
		}
		until = at
	}
	shown, _, err := a.waitingProjects(ctx, c)
	if err == nil {
		err = a.waitingService().Snooze(ctx, c.actor, shown, in.Ref, until)
	}
	switch {
	case errors.Is(err, esperapormi.ErrNotPerson):
		failNotPerson(w)
	case errors.Is(err, esperapormi.ErrNotWaiting):
		fail(w, http.StatusNotFound, "not_found", "Eso no está esperando por ti.")
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar.")
	default:
		out := waitingSnoozed{Ref: in.Ref}
		if !until.IsZero() {
			u := until.UTC()
			out.SnoozedUntil = &u
		}
		ok(w, out)
	}
}

func (a *API) waitingForMe(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	query := r.URL.Query()
	req := esperapormi.Request{Limit: limit, Kind: query.Get("kind"), Snoozed: query.Get("snoozed") == "true"}
	if cursor != "" {
		from, err := strconv.Atoi(cursor)
		if err != nil || from < 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		req.From = from
	}
	if req.Kind != "" && !slices.Contains(esperapormi.Kinds(), req.Kind) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "kind", esperapormi.Kinds())
		return
	}
	project := query.Get("project")
	if project != "" && strings.Count(project, "/") != 1 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "project se escribe organización/proyecto.")
		return
	}
	shown, names, err := a.waitingProjects(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	if project != "" {
		for id, name := range names {
			if strings.EqualFold(name, project) {
				req.Project = id
			}
		}
		if req.Project == uuid.Nil { // el que no existe y el que no lees contestan igual
			fail(w, http.StatusNotFound, "not_found", "No hay tal proyecto.")
			return
		}
	}
	svc := a.waitingService()
	ctx = idioma.Con(ctx, "es") // como el resto de la API
	if query.Get("summary") == "true" {
		var sum esperapormi.Summary
		if req.Project == uuid.Nil && req.Kind == "" && !req.Snoozed {
			sum, err = svc.Summary(ctx, c.actor, shown)
		} else {
			var list esperapormi.List
			req.Limit = 1
			list, err = svc.Waiting(ctx, c.actor, shown, req)
			sum = esperapormi.Summary{Total: list.Total, Stopped: list.Stopped, Counts: list.Counts, Snoozed: list.Snoozed,
				SnoozedStopped: list.SnoozedStopped, Truncated: list.Truncated, Incomplete: list.Incomplete}
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar la lista de lo que espera.")
			return
		}
		ok(w, waitingSummaryJSON{Total: sum.Total, Stopped: sum.Stopped, Counts: sum.Counts, Snoozed: sum.Snoozed,
			SnoozedStopped: sum.SnoozedStopped, Truncated: sum.Truncated, Incomplete: sum.Incomplete})
		return
	}
	list, err := svc.Waiting(ctx, c.actor, shown, req)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar la lista de lo que espera.")
		return
	}
	root := strings.TrimRight(a.d.BaseURL, "/")
	out := waitingJSON{Items: make([]waitingThingJSON, 0, len(list.Items)), Total: list.Total, Stopped: list.Stopped, Counts: list.Counts,
		Left: list.Left, Truncated: list.Truncated, Incomplete: list.Incomplete, Skipped: list.Skipped, Snoozed: list.Snoozed,
		SnoozedStopped: list.SnoozedStopped}
	for _, t := range list.Items {
		j := waitingThingJSON{Ref: t.Ref, Kind: t.Kind, Org: t.Org, Project: t.Project, Ask: t.Ask, Unless: t.Otherwise, Stopped: t.Stopped,
			URL: root + t.Path, Answers: make([]waitingAnswerJSON, 0, len(t.Answers))}
		if q := t.Pedido; q != nil {
			page := "/issues/" + strconv.Itoa(q.Number)
			if q.Number == 0 {
				page = "/cambio/" + strconv.FormatUint(q.Change, 10)
			}
			j.Request = &waitingPedido{Project: q.Org + "/" + q.Project, Number: q.Number, Change: q.Change, Title: q.Title,
				URL: a.projectBase(q.Org, q.Project) + page}
		}
		if !t.Since.IsZero() {
			since := t.Since.UTC()
			j.Since = &since
		}
		if !t.SnoozedUntil.IsZero() {
			until := t.SnoozedUntil.UTC()
			j.SnoozedUntil = &until
		}
		for _, x := range t.Answers {
			aj := waitingAnswerJSON{ID: x.ID, Label: x.Label, Method: x.Method, Path: x.Path, Body: x.Body, Needs: x.Needs, JH: x.JH, Tool: x.Tool}
			if x.Form != nil {
				aj.Web = &waitingForm{Action: x.Form.Action, Fields: x.Form.Fields, Needs: x.Form.Needs}
			}
			if x.Link != "" {
				aj.URL = root + x.Link
			}
			j.Answers = append(j.Answers, aj)
		}
		out.Items = append(out.Items, j)
	}
	if list.Next > 0 {
		next := encodeCursor(strconv.Itoa(list.Next))
		out.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, out)
}
