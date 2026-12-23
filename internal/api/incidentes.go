package api

// Incidentes del verificador por la API: los mismos que la web (internal/web/incidentes.go). El incidente es de jig
// (`verify_status`); el dueño (`incident_owners`) y las notas de postmortem (`incident_notes`) son de jighub. Leer pide
// project.read (las notas, además, ser miembro); tomar uno, soltarlo y escribir notas, project.land. Borrar una nota es eliminar para
// siempre: eso se hace en la web. Con ?trunk= todo eso vale para los de ese tronco: cada tronco numera los suyos y su dueño y sus
// notas van aparte, igual que su issue en la cola.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

const (
	// El mismo tope que la web y que el CHECK de la tabla (caracteres).
	incidentNoteMaxChars = 20000
	incidentNotesPerPage = 50
)

func (a *API) registerIncidents() {
	b := "/api/v1/projects/{org}/{project}/incidents"
	a.handle("GET "+b, a.any(a.incidentList))
	a.handle("GET "+b+"/metrics", a.any(a.incidentMetrics))
	a.handle("GET "+b+"/{id}", a.any(a.incidentGet))
	a.handle("GET "+b+"/{id}/report", a.any(a.incidentReport))
	a.handle("POST "+b+"/{id}/claim", a.need(a.incidentClaim))
	a.handle("DELETE "+b+"/{id}/claim", a.need(a.incidentRelease))
	a.handle("POST "+b+"/{id}/notes", a.need(a.incidentNoteAdd))
	a.handle("DELETE "+b+"/{id}/notes/{note}", a.need(a.incidentNoteDelete))
	a.handle("POST "+b+"/{id}/queue", a.need(a.incidentEnqueue))  // incidentes_cola.go
	a.handle("PUT "+b+"/auto-queue", a.need(a.incidentAutoQueue)) // incidentes_cola.go
}

type incidentOwnerJSON struct {
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name"`
	ClaimedAt   time.Time `json:"claimed_at"`
	// Agent es su nombre en jig, si lo dijo al tomarlo.
	Agent string `json:"agent,omitempty"`
	// SeenAt es su última señal de vida; Stale, que hace tanto que otro puede relevarlo (solo con el incidente abierto).
	SeenAt time.Time `json:"seen_at"`
	Stale  bool      `json:"stale,omitempty"`
}

func incidentOwner(handle, name, agent string, claimed, seen time.Time, open bool) *incidentOwnerJSON {
	return &incidentOwnerJSON{Handle: handle, DisplayName: name, Agent: agent, ClaimedAt: claimed.UTC(), SeenAt: seen.UTC(),
		Stale: open && incidentes.Caducada(seen, time.Now())}
}

type incidentItemJSON struct {
	ID       int64     `json:"id"`
	Open     bool      `json:"open"`
	Reason   string    `json:"reason"`
	OpenedAt time.Time `json:"opened_at"`
	// ClosedAt falta si sigue abierto o si jig no guardó la hora.
	ClosedAt      *time.Time         `json:"closed_at"`
	ClosedByTx    uint64             `json:"closed_by_tx,omitempty"`
	DismissedBy   string             `json:"dismissed_by,omitempty"`
	DismissReason string             `json:"dismiss_reason,omitempty"`
	LastGreen     uint64             `json:"last_green"`
	Suspects      []uint64           `json:"suspects"`
	Tests         []string           `json:"tests"`
	Agent         string             `json:"responsible_agent,omitempty"`
	CulpritTx     uint64             `json:"culprit_tx,omitempty"`
	CulpritMotive string             `json:"culprit_motive,omitempty"`
	RevertTx      uint64             `json:"revert_tx,omitempty"`
	Owner         *incidentOwnerJSON `json:"owner"`
	// Issue es el issue con el que se mandó a la cola de agentes, si se mandó.
	Issue int `json:"issue,omitempty"`
	// Notes es cuántas notas de postmortem tiene; falta para quien no es miembro.
	Notes *int   `json:"notes,omitempty"`
	URL   string `json:"url"`
	// Trunk va en los de un tronco que no es principal.
	Trunk string `json:"trunk,omitempty"`
}

// ofTrunk marca uno de otro tronco, que no tiene página de incidente: se mira en el tronco.
func (x *incidentItemJSON) ofTrunk(base, trunk string) {
	x.Trunk, x.URL = trunk, base+"/troncos?tronco="+url.QueryEscape(trunk)
}

// incidentOnTrunk añade a lo que se audita el tronco del incidente, si no es principal.
func incidentOnTrunk(detail map[string]any, trunk string) map[string]any {
	if trunk != "" {
		detail["tronco"] = trunk
	}
	return detail
}

type incidentNoteJSON struct {
	ID int64 `json:"id"`
	// Author va vacío si la cuenta ya no existe.
	Author string    `json:"author"`
	At     time.Time `json:"at"`
	Body   string    `json:"body"`
	// InProjectNotes: al escribirla en un incidente cerrado, quedó también en las notas para agentes del proyecto.
	InProjectNotes bool `json:"in_project_notes,omitempty"`
}

type incidentDetailJSON struct {
	incidentItemJSON
	Summary string `json:"summary"`
	// Gone: jig ya no guarda el incidente y solo quedan las notas de jighub.
	Gone bool `json:"gone"`
	// NotesHidden: quien llama no es miembro y no las lee.
	NotesHidden bool               `json:"notes_hidden"`
	NoteList    []incidentNoteJSON `json:"note_list"`
	NotePage    int                `json:"notes_page"`
	NotePages   int                `json:"notes_pages"`
}

type incidentClaimJSON struct {
	ID    int64             `json:"id"`
	Owner incidentOwnerJSON `json:"owner"`
	// RelievedFrom es a quién se ha relevado, si la toma anterior había caducado.
	RelievedFrom string `json:"relieved_from,omitempty"`
}

// incidentFound es un incidente con lo que solo se enseña al pedir uno.
type incidentFound struct {
	incidentItemJSON
	summary string
}

// incidentsOf junta el incidente abierto y la historia de jig, del más reciente al más antiguo.
func incidentsOf(v jigd.VerifyFull) []incidentFound {
	from := func(in jigd.Incident) incidentFound {
		x := incidentFound{summary: in.Summary, incidentItemJSON: incidentItemJSON{ID: in.ID, Reason: in.Reason, OpenedAt: time.UnixMilli(in.OpenedMs).UTC(),
			LastGreen: in.Green, Suspects: append([]uint64{}, in.Suspects...), Tests: append([]string{}, in.Tests...)}}
		if rs := in.Responsible; rs != nil {
			x.Agent, x.CulpritTx, x.CulpritMotive = rs.Agent, rs.Tx, mensaje.Titulo(rs.Motive)
		}
		for _, rv := range v.Reverts {
			if rv.IncidentID != nil && *rv.IncidentID == in.ID {
				x.RevertTx = rv.RevertTx
				break
			}
		}
		return x
	}
	var out []incidentFound
	open := v.Incident
	if open != nil {
		x := from(*open)
		x.Open = true
		out = append(out, x)
	}
	for _, h := range v.History {
		if open != nil && h.ID == open.ID {
			continue
		}
		x := from(h.Incident)
		if h.ClosedMs > 0 && h.ClosedMs >= h.OpenedMs {
			at := time.UnixMilli(h.ClosedMs).UTC()
			x.ClosedAt = &at
		}
		if h.ClosedBy != nil {
			x.ClosedByTx = *h.ClosedBy
		}
		if d := h.Dismissed; d != nil {
			x.DismissedBy, x.DismissReason = d.Agent, d.Reason
		}
		if x.RevertTx == 0 && h.RevertTx != nil {
			x.RevertTx = *h.RevertTx
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(x, y incidentFound) int {
		return strings.Compare(incidentKey(y.incidentItemJSON), incidentKey(x.incidentItemJSON))
	})
	return out
}

func incidentKey(x incidentItemJSON) string { return numKey(x.OpenedAt.UnixMilli()) + numKey(x.ID) }

func incidentParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese incidente.")
		return 0, false
	}
	return id, true
}

// incidentsRead lee de jig los incidentes del proyecto; si no puede, contesta el error.
func (a *API) incidentsRead(w http.ResponseWriter, ctx context.Context, p store.Project) ([]incidentFound, bool) {
	v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return nil, false
	}
	return incidentsOf(v), true
}

func incidentByID(rows []incidentFound, id int64) (incidentFound, bool) {
	for _, x := range rows {
		if x.ID == id {
			return x, true
		}
	}
	return incidentFound{}, false
}

// incidentOwners son las tomas del tronco (vacío: principal).
func (a *API) incidentOwners(ctx context.Context, p store.Project, trunk string) ([]store.ListIncidentOwnersRow, error) {
	if trunk == "" {
		return a.d.Q.ListIncidentOwners(ctx, p.ID)
	}
	rows, err := a.d.Q.ListTrunkIncidentOwners(ctx, store.ListTrunkIncidentOwnersParams{ProjectID: p.ID, Trunk: trunk})
	out := make([]store.ListIncidentOwnersRow, len(rows))
	for i, o := range rows {
		out[i] = store.ListIncidentOwnersRow(o)
	}
	return out, err
}

// incidentNoteCounts son las notas que tiene cada incidente del tronco (vacío: principal).
func (a *API) incidentNoteCounts(ctx context.Context, p store.Project, trunk string) (map[int64]int, error) {
	out := map[int64]int{}
	if trunk == "" {
		rows, err := a.d.Q.CountIncidentNotes(ctx, p.ID)
		for _, c := range rows {
			out[c.IncidentID] = int(c.Notes)
		}
		return out, err
	}
	rows, err := a.d.Q.CountTrunkIncidentNotes(ctx, store.CountTrunkIncidentNotesParams{ProjectID: p.ID, Trunk: trunk})
	for _, c := range rows {
		out[c.IncidentID] = int(c.Notes)
	}
	return out, err
}

// incidentDecorate pone la dirección, el dueño y, a los miembros, cuántas notas hay. El tronco es el de ctx.
func (a *API) incidentDecorate(ctx context.Context, base string, p store.Project, member bool, items []incidentItemJSON) error {
	trunk := jigd.TrunkOf(ctx)
	owners, err := a.incidentOwners(ctx, p, trunk)
	if err != nil {
		return err
	}
	sent := map[int64]int{}
	if a.iss.Issues != nil {
		if sent, err = a.iss.Issues.IncidentIssues(ctx, conv.Project{ID: p.ID}); err != nil {
			return err
		}
	}
	notes := map[int64]int{}
	if member {
		if notes, err = a.incidentNoteCounts(ctx, p, trunk); err != nil {
			return err
		}
	}
	for i := range items {
		x := &items[i]
		if trunk == "" {
			x.URL = base + "/incidentes/" + strconv.FormatInt(x.ID, 10)
		} else {
			x.ofTrunk(base, trunk)
		}
		x.Issue = sent[x.ID]
		for _, o := range owners {
			if o.IncidentID == x.ID {
				x.Owner = incidentOwner(o.Handle, o.DisplayName, o.Agent, o.ClaimedAt.Time, o.RenewedAt.Time, x.Open)
			}
		}
		if member {
			n := notes[x.ID]
			x.Notes = &n
		}
	}
	return nil
}

func (a *API) incidentList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := readTrunk(r).Context()
	rows, good := a.incidentsRead(w, ctx, p)
	if !good {
		return
	}
	out := make([]incidentItemJSON, 0, len(rows))
	for _, x := range rows {
		out = append(out, x.incidentItemJSON)
	}
	if err := a.incidentDecorate(ctx, a.base(org, p), p, a.member(ctx, c, p), out); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los incidentes.")
		return
	}
	if pg, good := paginate(w, r, out, incidentKey, descKey); good {
		ok(w, pg)
	}
}

func (a *API) incidentGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, good := incidentParam(w, r)
	if !good {
		return
	}
	ctx := readTrunk(r).Context()
	rows, good := a.incidentsRead(w, ctx, p)
	if !good {
		return
	}
	trunk := jigd.TrunkOf(ctx)
	unread := func() { fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el incidente.") }
	member := a.member(ctx, c, p)
	total := 0
	if member {
		n, err := a.d.Q.CountNotesOfIncident(ctx, store.CountNotesOfIncidentParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk})
		if err != nil {
			unread()
			return
		}
		total = int(n)
	}
	x, found := incidentByID(rows, id)
	// jig solo conserva los últimos: con notas, el incidente sigue existiendo para leerlas.
	if !found && total == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese incidente.")
		return
	}
	if !found {
		x = incidentFound{incidentItemJSON: incidentItemJSON{ID: id, Suspects: []uint64{}, Tests: []string{}}}
	}
	items := []incidentItemJSON{x.incidentItemJSON}
	if err := a.incidentDecorate(ctx, a.base(org, p), p, member, items); err != nil {
		unread()
		return
	}
	out := incidentDetailJSON{incidentItemJSON: items[0], Summary: x.summary, Gone: !found, NotesHidden: !member, NoteList: []incidentNoteJSON{}}
	if member {
		out.NotePages = max((total+incidentNotesPerPage-1)/incidentNotesPerPage, 1)
		page, _ := strconv.Atoi(r.URL.Query().Get("notes_page"))
		out.NotePage = min(max(page, 1), out.NotePages)
		notes, err := a.d.Q.ListIncidentNotes(ctx, store.ListIncidentNotesParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk,
			MaxRows: incidentNotesPerPage, Skip: int32((out.NotePage - 1) * incidentNotesPerPage)})
		if err != nil {
			unread()
			return
		}
		for _, n := range notes {
			j := incidentNoteJSON{ID: n.ID, At: n.CreatedAt.Time.UTC(), Body: n.Body}
			if n.AuthorHandle != nil {
				j.Author = *n.AuthorHandle
			}
			out.NoteList = append(out.NoteList, j)
		}
	}
	ok(w, out)
}

// incidentClaim deja a quien llama como dueño del incidente abierto. Un agente lo toma a su nombre; no se le quita a quien ya
// lo tiene mientras dé señales de vida. Repetirlo quien lo tiene la renueva.
func (a *API) incidentClaim(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, good := incidentParam(w, r)
	if !good || !a.needLand(w, r, c, p, "incident", p.Slug+"/"+strconv.FormatInt(id, 10)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	ctx := readTrunk(r).Context()
	trunk := jigd.TrunkOf(ctx)
	rows, good := a.incidentsRead(w, ctx, p)
	if !good {
		return
	}
	x, found := incidentByID(rows, id)
	switch {
	case !found:
		fail(w, http.StatusNotFound, "not_found", "No existe ese incidente.")
		return
	case !x.Open:
		fail(w, http.StatusConflict, "conflict", "Ese incidente ya está cerrado: no hay nada que tomar.")
		return
	}
	o, from, err := incidentes.Tomar(ctx, a.d.Q, p.ID, id, c.actor.ID, r.URL.Query().Get("agent"), time.Now())
	var taken *incidentes.Tomado
	switch {
	case errors.As(err, &taken):
		fail(w, http.StatusConflict, "conflict", taken.Error())
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar que tomas el incidente.")
		return
	}
	detail := incidentOnTrunk(map[string]any{"proyecto": p.Slug, "incidente": id, "origen": "api"}, trunk)
	if from != "" {
		detail["relevo_de"] = from
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "incident.claim", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: c.ip,
		Detail: detail}.By(c.actor))
	if a.t.OnIncidentClaim != nil {
		a.t.OnIncidentClaim(context.WithoutCancel(ctx), p, id)
	}
	ok(w, incidentClaimJSON{ID: id, Owner: *incidentOwner(o.Handle, o.DisplayName, o.Agent, o.ClaimedAt.Time, o.RenewedAt.Time, true), RelievedFrom: from})
}

// incidentRelease suelta la toma: la propia o, una persona con los ajustes del proyecto, la de otro. No hace falta que jig
// conserve el incidente.
func (a *API) incidentRelease(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, good := incidentParam(w, r)
	if !good || !a.needLand(w, r, c, p, "incident", p.Slug+"/"+strconv.FormatInt(id, 10)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	ctx := r.Context()
	trunk := jigd.TrunkOf(readTrunk(r).Context())
	broken := func() { fail(w, http.StatusInternalServerError, "server_error", "No se pudo soltar el incidente.") }
	o, err := a.d.Q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, http.StatusNotFound, "not_found", "Ese incidente no lo tiene nadie.")
		return
	case err != nil:
		broken()
		return
	}
	if o.UserID != c.actor.ID && !(c.actor.IsHuman() && a.can(ctx, c, authz.ProjectSettings, p)) {
		fail(w, http.StatusForbidden, "forbidden", "Lo tiene @"+o.Handle+": solo su dueño, o una persona que gestione el proyecto, puede soltarlo.")
		return
	}
	if _, err := a.d.Q.ReleaseIncidentClaim(ctx, store.ReleaseIncidentClaimParams{ProjectID: p.ID, IncidentID: id, UserID: o.UserID, Trunk: trunk}); err != nil {
		broken()
		return
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "incident.release", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: c.ip,
		Detail: incidentOnTrunk(map[string]any{"proyecto": p.Slug, "incidente": id, "de": o.Handle, "origen": "api"}, trunk)}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
}

// incidentNoteAdd guarda una nota de postmortem, con el mismo cupo y tope que en la web. No se editan.
func (a *API) incidentNoteAdd(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, good := incidentParam(w, r)
	if !good || !a.needLand(w, r, c, p, "incident", p.Slug+"/"+strconv.FormatInt(id, 10)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in textIn
	if !decodeBody(w, r, &in) {
		return
	}
	body := strings.TrimSpace(in.Body)
	switch n := utf8.RuneCountInString(body); {
	case n == 0:
		fail(w, http.StatusUnprocessableEntity, "invalid", "La nota está vacía.")
		return
	case n > incidentNoteMaxChars:
		fail(w, http.StatusUnprocessableEntity, "invalid", "La nota pasa de "+strconv.Itoa(incidentNoteMaxChars)+" caracteres (tiene "+strconv.Itoa(n)+"). Divídela en dos.")
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	ctx := readTrunk(r).Context()
	trunk := jigd.TrunkOf(ctx)
	// Solo se escribe sobre un incidente que jig conoce: así nadie llena de notas un número inventado.
	rows, good := a.incidentsRead(w, ctx, p)
	if !good {
		return
	}
	x, found := incidentByID(rows, id)
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe ese incidente.")
		return
	}
	author := c.actor.ID
	var n store.InsertIncidentNoteRow
	err := a.t.Conv.WriteCharged(ctx, c.convActor(), p.ID, conv.WriteNote, len(body), func(ctx context.Context, q *store.Queries) (err error) {
		n, err = q.InsertIncidentNote(ctx, store.InsertIncidentNoteParams{ProjectID: p.ID, IncidentID: id, AuthorID: &author, Body: body, Trunk: trunk})
		return err
	})
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "incident.note", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), Result: result, IP: c.ip,
		Detail: incidentOnTrunk(map[string]any{"proyecto": p.Slug, "incidente": id, "origen": "api"}, trunk)}.By(c.actor))
	if err != nil {
		a.failConv(w, err)
		return
	}
	hechos.NotaDeIncidenteDeTronco(ctx, a.d.Q, p, hechos.IncidentNoteAdded, c.actor, trunk, id, n.ID)
	// Escribir es señal de vida de quien lo tiene; si no es suyo, no hace nada.
	if err := a.d.Q.RenewIncidentClaim(context.WithoutCancel(ctx), store.RenewIncidentClaimParams{ProjectID: p.ID, IncidentID: id, UserID: c.actor.ID, Trunk: trunk}); err != nil {
		slog.WarnContext(ctx, "incidente: nota sin renovar la toma", "proyecto", p.Slug, "error", err)
	}
	inNotes := !x.Open && a.keepClosingNote(context.WithoutCancel(ctx), c, p, id, r.URL.Query().Get("agent"), body)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(incidentNoteJSON{ID: n.ID, Author: c.actor.Handle, At: n.CreatedAt.Time.UTC(), Body: body, InProjectNotes: inNotes})
}

// incidentNoteDelete borra una nota propia y devuelve su espacio, como en la web: es la única forma de quitar la de un tronco
// de versión, que no tiene página. Solo una persona (no tiene vuelta). Queda en la auditoría, sin el texto, en la misma
// transacción.
func (a *API) incidentNoteDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Borrar una nota no tiene vuelta: lo hace la persona que la escribió. Un agente corrige con otra nota.")
		return
	}
	id, good := incidentParam(w, r)
	if !good || !a.needLand(w, r, c, p, "incident", p.Slug+"/"+strconv.FormatInt(id, 10)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	note, err := strconv.ParseInt(r.PathValue("note"), 10, 64)
	if err != nil || note <= 0 {
		fail(w, http.StatusNotFound, "not_found", "No tienes una nota con ese número en este incidente.")
		return
	}
	ctx := r.Context()
	trunk := jigd.TrunkOf(readTrunk(r).Context())
	err = a.t.Conv.DeleteWritten(ctx, p.ID, c.actor.ID, func(ctx context.Context, q *store.Queries) (int, error) {
		n, err := q.DeleteIncidentNote(ctx, store.DeleteIncidentNoteParams{ID: note, ProjectID: p.ID, IncidentID: id, AuthorID: c.actor.ID, Trunk: trunk})
		if err != nil {
			return 0, err
		}
		return int(n), audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: "incident.note.delete", ResourceKind: "incident",
			ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: c.ip,
			Detail: incidentOnTrunk(map[string]any{"proyecto": p.Slug, "incidente": id, "nota": note, "origen": "api"}, trunk)}.By(c.actor))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "not_found", "No tienes una nota con ese número en este incidente.")
		return
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	hechos.NotaDeIncidenteDeTronco(ctx, a.d.Q, p, hechos.IncidentNoteDeleted, c.actor, trunk, id, note)
	w.WriteHeader(http.StatusNoContent)
}
