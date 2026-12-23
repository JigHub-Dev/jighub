package api

// Lo que la web hace en un tablero y faltaba en la API: opciones de campo, iteraciones, vistas compartidas, reglas, editar,
// convertir y archivar ítems. Pide lo mismo que el resto de escrituras (org.project.create). Borrar un campo, opción o
// iteración con valores pide confirmar cuántos se quitan (deletePart); lo que quita un agente queda en la papelera del
// tablero (boards_papelera.go). Borrar un tablero entero no está en la API;
// hacerlo público pide lo suyo (refusesPublish, boards.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
)

const auditBoardWrite = "board.write"

type boardStatus struct {
	http.ResponseWriter
	code int
	dry  bool // un simulacro (dry_run): no hay cambio que auditar
}

func (s *boardStatus) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

// write es la puerta de las rutas de tableros que escriben: la de toda escritura y, para un agente, la línea de auditoría que
// lo nombra.
func (a *boardAPI) write(h handler) http.HandlerFunc {
	return a.need(func(w http.ResponseWriter, r *http.Request, c caller) {
		if c.actor.IsHuman() {
			h(w, r, c)
			return
		}
		st := &boardStatus{ResponseWriter: w, code: http.StatusOK}
		h(st, r, c)
		if st.code >= 300 || st.dry {
			return
		}
		org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
		if err != nil {
			return
		}
		id := org.Slug
		if n := r.PathValue("number"); n != "" {
			id += "/" + n
		}
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: auditBoardWrite, ResourceKind: "board", ResourceID: id, IP: c.ip,
			Detail: map[string]any{"ruta": r.Pattern, "item": r.PathValue("item")}}.By(c.actor))
	})
}

type boardLosesOut struct {
	Values int `json:"values"` // valores de ítems que se perderían
}

// deletePart borra un campo, opción o iteración. Con valores puestos la primera petición no borra: dice cuántos son y hay que
// repetirla con `confirm_values` igual a ese número (persona o agente).
func (a *boardAPI) deletePart(w http.ResponseWriter, r *http.Request, c caller, b boards.Board, part boards.Part, id uuid.UUID) {
	var confirm *int
	if v := r.URL.Query().Get("confirm_values"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "confirm_values es un número.",
				campoerr.Dato{Field: "confirm_values", Expected: "un número entero desde 0"})
			return
		}
		confirm = &n
	}
	values, err := a.Boards.DeleteConfirmed(r.Context(), b, c.actor, part, id, confirm)
	if !errors.Is(err, boards.ErrLosesValues) {
		a.noContent(w, err)
		return
	}
	status, code := http.StatusUnprocessableEntity, "invalid"
	if confirm != nil { // cambió desde que se contó
		status, code = http.StatusConflict, "conflict"
	}
	failDetails(w, status, code, fmt.Sprintf("Borrar esto quita %d valores puestos en los ítems: repite con `confirm_values` igual a %d (en `jh`, `--valores %d`). Si lo borra una persona no se deshace; si es un agente, queda en la papelera del tablero.", values, values, values),
		withSet(boardLosesOut{Values: values}, "confirm_values", values))
}

func (a *boardAPI) editRoutes(base string) {
	n := base + "/{number}"
	a.handle("PATCH "+n+"/fields/{field}", a.write(a.boardFieldRename))
	a.handle("POST "+n+"/fields/{field}/options", a.write(a.boardOptionAdd))
	a.handle("PATCH "+n+"/fields/{field}/options/{option}", a.write(a.boardOptionPatch))
	a.handle("DELETE "+n+"/fields/{field}/options/{option}", a.write(a.boardOptionDelete))
	a.handle("POST "+n+"/fields/{field}/iterations", a.write(a.boardIterationsAdd))
	a.handle("PATCH "+n+"/fields/{field}/iterations/{iteration}", a.write(a.boardIterationPatch))
	a.handle("POST "+n+"/fields/{field}/iterations/{iteration}/rollover", a.write(a.boardIterationRollover)) // boards_iteraciones.go
	a.handle("DELETE "+n+"/fields/{field}/iterations/{iteration}", a.write(a.boardIterationDelete))
	a.handle("POST "+n+"/views", a.write(a.boardViewCreate))
	a.handle("PATCH "+n+"/views/{id}", a.write(a.boardViewPatchOne))
	a.handle("DELETE "+n+"/views/{id}", a.write(a.boardViewDelete))
	a.handle("PUT "+n+"/rules/{trigger}", a.write(a.boardRuleSet))
	a.handle("DELETE "+n+"/rules/{trigger}", a.write(a.boardRuleClear))
	a.handle("PATCH "+n+"/items/{item}", a.write(a.boardDraftPatch))
	a.handle("POST "+n+"/items/{item}/convert", a.write(a.boardDraftConvert))
	a.handle("PUT "+n+"/items/{item}/archived", a.write(a.boardItemArchive))
	a.handle("DELETE "+n+"/items/{item}/archived", a.write(a.boardItemUnarchive))
	a.handle("GET "+n+"/archived", a.need(a.boardArchived))
	a.removedRoutes(n) // boards_papelera.go
}

// ---- campos, opciones, iteraciones ----

// editField resuelve el tablero (para cambiarlo) y el campo de la ruta, por id o nombre.
func (a *boardAPI) editField(w http.ResponseWriter, r *http.Request, c caller) (boards.Board, boards.Field, bool) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return b, boards.Field{}, false
	}
	fields, err := a.Boards.Fields(r.Context(), b)
	if err != nil {
		a.failBoard(w, err)
		return b, boards.Field{}, false
	}
	f, found := fieldFrom(&boards.Data{Fields: fields}, r.PathValue("field"))
	if !found {
		a.failBoard(w, boards.ErrField)
		return b, f, false
	}
	return b, f, true
}

func optionFrom(f boards.Field, ref string) (boards.Option, bool) {
	for _, o := range f.Options {
		if o.ID.String() == ref || strings.EqualFold(o.Name, ref) {
			return o, true
		}
	}
	return boards.Option{}, false
}

func iterationFrom(f boards.Field, ref string) (boards.Iteration, bool) {
	for _, i := range f.Iterations {
		if i.ID.String() == ref || strings.EqualFold(i.Title, ref) {
			return i, true
		}
	}
	return boards.Iteration{}, false
}

func optionView(o boards.Option) fieldOptionJSON {
	return fieldOptionJSON{ID: o.ID.String(), Name: o.Name, Color: o.Color, Description: o.Description, Limit: o.Limit, ClosesIssue: o.ClosesIssue}
}

func iterationView(i boards.Iteration) iterationJSON {
	return iterationJSON{ID: i.ID.String(), Title: i.Title, StartsOn: i.Start.Format("2006-01-02"), EndsOn: i.End().Format("2006-01-02"), Days: i.Days, Limit: i.Limit}
}

func created(w http.ResponseWriter, v any) {
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *boardAPI) noContent(w http.ResponseWriter, err error) {
	if err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *boardAPI) boardFieldRename(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	var in boardFieldRenameIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	a.noContent(w, a.Boards.RenameField(r.Context(), b, f.ID, in.Name))
}

func (a *boardAPI) boardOptionAdd(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	var in boardOptionIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	o, err := a.Boards.AddOption(r.Context(), b, f.ID, boards.OptionInput{Name: in.Name, Color: in.Color, Description: in.Description})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	created(w, optionView(o))
}

func (a *boardAPI) boardOptionPatch(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	cur, found := optionFrom(f, r.PathValue("option"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", boards.ErrOption.Error())
		return
	}
	var in boardOptionPatchIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	next := boards.OptionInput{Name: cur.Name, Color: cur.Color, Description: cur.Description}
	if in.Name != nil {
		next.Name = *in.Name
	}
	if in.Color != nil {
		next.Color = *in.Color
	}
	if in.Description != nil {
		next.Description = *in.Description
	}
	o, err := a.Boards.UpdateOption(r.Context(), b, cur.ID, next)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	if in.ClosesIssue != nil {
		if err := a.Boards.SetOptionCloses(r.Context(), b, cur.ID, *in.ClosesIssue); err != nil {
			a.failBoard(w, err)
			return
		}
		o.ClosesIssue = *in.ClosesIssue
	}
	ok(w, optionView(o))
}

func (a *boardAPI) boardOptionDelete(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	cur, found := optionFrom(f, r.PathValue("option"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", boards.ErrOption.Error())
		return
	}
	a.deletePart(w, r, c, b, boards.PartOption, cur.ID)
}

func (a *boardAPI) boardIterationsAdd(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	var in boardIterationsIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	its, err := a.Boards.AddIterations(r.Context(), b, f.ID, in.Count)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := boardIterationsOut{Data: []iterationJSON{}}
	for _, i := range its {
		out.Data = append(out.Data, iterationView(i))
	}
	created(w, out)
}

func (a *boardAPI) boardIterationPatch(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	cur, found := iterationFrom(f, r.PathValue("iteration"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", boards.ErrIteration.Error())
		return
	}
	var in boardIterationPatchIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	title, start, days := cur.Title, cur.Start, cur.Days
	if in.Title != nil {
		title = *in.Title
	}
	if in.StartsOn != nil {
		t, err := boards.ParseDate(*in.StartsOn)
		if err != nil {
			a.failBoard(w, campoerr.Con(err, campoerr.Dato{Field: "starts_on", Expected: expectedDay}))
			return
		}
		start = t
	}
	if in.Days != nil {
		days = *in.Days
	}
	i, err := a.Boards.UpdateIteration(r.Context(), b, cur.ID, title, start, days)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, iterationView(i))
}

func (a *boardAPI) boardIterationDelete(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	cur, found := iterationFrom(f, r.PathValue("iteration"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", boards.ErrIteration.Error())
		return
	}
	a.deletePart(w, r, c, b, boards.PartIteration, cur.ID)
}

// ---- vistas compartidas ----

// sharedView busca una vista del tablero (no las propias de nadie) y cuántas hay.
func (a *boardAPI) sharedView(w http.ResponseWriter, r *http.Request, b boards.Board) (boards.View, int, bool) {
	vs, err := a.Boards.Views(r.Context(), b)
	if err != nil {
		a.failBoard(w, err)
		return boards.View{}, 0, false
	}
	for _, v := range vs {
		if v.ID.String() == r.PathValue("id") {
			return v, len(vs), true
		}
	}
	a.failBoard(w, boards.ErrView)
	return boards.View{}, 0, false
}

func (a *boardAPI) boardViewCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardMyViewIn
	if !a.decodeBody(w, r, &in) || !a.viewKeys(w, r, b, boards.ViewConfig{}, &in.Sort, &in.Group, &in.Columns) {
		return
	}
	v, err := a.Boards.AddView(r.Context(), b, in.Name, in.Layout, boards.ViewConfig{
		Filter: strings.TrimSpace(in.Filter), Sort: in.Sort, Desc: in.Desc, Group: in.Group, Columns: in.Columns,
		Field: in.Field, Dates: in.Dates, Start: in.Start, Scale: in.Scale,
	})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := viewView(v, uuid.Nil)
	out.URL = a.boardPageURL(r, b) + "?v=" + out.ID
	created(w, out)
}

func (a *boardAPI) boardViewPatchOne(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	v, _, good := a.sharedView(w, r, b)
	if !good {
		return
	}
	var in boardMyViewPatch
	if !a.decodeBody(w, r, &in) || !a.viewKeys(w, r, b, v.Config, in.Sort, in.Group, in.Columns) {
		return
	}
	name := v.Name
	if in.Name != nil {
		name = *in.Name
	}
	cfg := boards.MyViewChange{Filter: in.Filter, Sort: in.Sort, Desc: in.Desc, Group: in.Group, Columns: in.Columns,
		Field: in.Field, Dates: in.Dates, Start: in.Start, Scale: in.Scale}.Apply(v.Config)
	out, err := a.Boards.UpdateView(r.Context(), b, v.ID, name, v.Layout, cfg)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, viewView(out, uuid.Nil))
}

func (a *boardAPI) boardViewDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	v, total, good := a.sharedView(w, r, b)
	if !good {
		return
	}
	if total <= 1 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "El tablero necesita al menos una vista.")
		return
	}
	a.noContent(w, a.Boards.DeleteView(r.Context(), b, c.actor, v.ID))
}

// ---- reglas ----

func (a *boardAPI) boardRuleSet(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardRuleIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	fields, err := a.Boards.Fields(r.Context(), b)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	f, found := fieldFrom(&boards.Data{Fields: fields}, in.Field)
	if !found {
		a.failBoard(w, boards.ErrRule)
		return
	}
	o, found := optionFrom(f, in.Option)
	if !found {
		a.failBoard(w, boards.ErrRule)
		return
	}
	a.noContent(w, a.Boards.SetRule(r.Context(), b, r.PathValue("trigger"), f.ID, o.ID))
}

func (a *boardAPI) boardRuleClear(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	a.noContent(w, a.Boards.ClearRule(r.Context(), b, r.PathValue("trigger")))
}

// ---- ítems ----

// editItem resuelve el tablero (para cambiarlo) y la fila del ítem de la ruta, si quien pide puede leer su proyecto.
func (a *boardAPI) editItem(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, boards.Board, store.BoardItem, bool) {
	org, b, good := a.boardEditor(w, r, c)
	if !good {
		return org, b, store.BoardItem{}, false
	}
	id, good := a.itemFor(w, r, c, b)
	if !good {
		return org, b, store.BoardItem{}, false
	}
	it, err := a.Boards.ItemRow(r.Context(), b, id)
	if err != nil {
		a.failBoard(w, err)
		return org, b, it, false
	}
	return org, b, it, true
}

// writeItem contesta el ítem tal como queda.
func (a *boardAPI) writeItem(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, b boards.Board, id uuid.UUID) {
	d, err := a.Boards.Load(r.Context(), b, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	for _, it := range d.Items {
		if it.ID == id {
			ok(w, a.itemView(org, d, it))
			return
		}
	}
	ok(w, map[string]string{"id": id.String()})
}

func (a *boardAPI) boardDraftPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, it, good := a.editItem(w, r, c)
	if !good {
		return
	}
	var in boardDraftPatchIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	if it.ProjectID != nil {
		a.failBoard(w, boards.ErrNotDraft)
		return
	}
	title, body := it.Title, it.Body
	if in.Title != nil {
		title = *in.Title
	}
	if in.Body != nil {
		body = *in.Body
	}
	if err := a.Boards.UpdateDraft(r.Context(), b, it.ID, title, body, a.boardActor(c)); err != nil {
		a.failBoard(w, err)
		return
	}
	a.writeItem(w, r, c, org, b, it.ID)
}

// boardDraftConvert abre un issue con el borrador. Además de cambiar el tablero pide lo que abrir un issue en ese proyecto:
// leerlo, `project.comment`, sus bloqueos y límites, que no esté archivado y que no exija plantilla.
func (a *boardAPI) boardDraftConvert(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, it, good := a.editItem(w, r, c)
	if !good {
		return
	}
	var in boardConvertIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: strings.TrimPrefix(strings.TrimSpace(in.Project), org.Slug+"/")})
	if err != nil || !a.can(ctx, c, authz.ProjectRead, p) {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Indica en «project» un proyecto de la organización donde puedas abrir issues.",
			campoerr.Dato{Field: "project", Expected: "un proyecto de la organización donde puedas abrir issues"})
		return
	}
	switch {
	case p.JigdDoubtMs != nil:
		fail(w, http.StatusConflict, "conflict", "En jig este proyecto se volvió a crear con el mismo nombre: un dueño tiene que decidir en la web cuál es.")
		return
	case p.ArchivedAt.Valid:
		fail(w, http.StatusForbidden, codeArchived, msgArchived)
		return
	case !a.can(ctx, c, authz.ProjectComment, p):
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	if !a.catalog(r.Context(), c, p).BlankEnabled {
		fail(w, http.StatusUnprocessableEntity, "template_required", "Este proyecto exige una plantilla para abrir issues: ábrelo desde el proyecto.")
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
	if _, err := a.Boards.ConvertDraft(r.Context(), b, it.ID, cp, a.boardActor(c)); err != nil {
		if errors.Is(err, boards.ErrItem) || errors.Is(err, boards.ErrClosed) || errors.Is(err, boards.ErrNotDraft) || errors.Is(err, boards.ErrDraftChanged) {
			a.failBoard(w, err)
		} else {
			a.failIssue(w, err)
		}
		return
	}
	a.writeItem(w, r, c, org, b, it.ID)
}

// boardItemArchive saca un issue de las vistas sin perder sus valores. Un borrador no se archiva.
func (a *boardAPI) boardItemArchive(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, it, good := a.editItem(w, r, c)
	if !good {
		return
	}
	if it.ProjectID == nil || it.IssueNumber == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Un borrador no se archiva: conviértelo en issue.")
		return
	}
	a.noContent(w, a.Boards.Archive(r.Context(), b, *it.ProjectID, int(*it.IssueNumber)))
}

func (a *boardAPI) boardItemUnarchive(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, it, good := a.editItem(w, r, c)
	if !good {
		return
	}
	a.noContent(w, a.Boards.Unarchive(r.Context(), b, it.ID))
}

// boardArchived son los archivados que quien pide puede leer, por páginas. Pide poder cambiar el tablero, como los ajustes
// de la web.
func (a *boardAPI) boardArchived(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var after *boards.ArchivedCursor
	if cursor != "" {
		at, id, err := parseDeliveryCursor(cursor) // «momento|id», como el historial de entregas
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		after = &boards.ArchivedCursor{At: at, ID: id}
	}
	list, more, err := a.Boards.ArchivedPage(r.Context(), b, a.Access.Readable(r.Context(), c.actor), after, limit)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	pg := Page[boardArchivedJSON]{Data: make([]boardArchivedJSON, 0, len(list))}
	for _, x := range list {
		pg.Data = append(pg.Data, boardArchivedJSON{ID: x.ItemID.String(), Project: x.Project, Number: x.Number, Title: x.Title, ArchivedAt: x.At})
	}
	if more && len(list) > 0 {
		last := list[len(list)-1]
		next := encodeCursor(last.At.UTC().Format(time.RFC3339Nano) + "|" + last.ItemID.String())
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}
