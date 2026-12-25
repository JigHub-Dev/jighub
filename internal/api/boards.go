package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// API de Tableros de planificación: /api/v1/orgs/{org}/boards. Los permisos son los de la web, por Can():
// leer = boards.Access.CanRead (según la visibilidad del tablero) y cada ítem solo si el proyecto del issue se puede leer;
// cambiar = org.project.create. Guía: docs/TABLEROS.md.

// BoardTools son los servicios que necesita la API de tableros. Se conectan con SetBoards porque nacen después que la API.
type BoardTools struct {
	Boards *boards.Service
	Access boards.Access
}

// boardAPI son los manejadores de tableros: la API más sus servicios (así la estructura API no cambia con cada pieza).
type boardAPI struct {
	*API
	BoardTools
}

// SetBoards registra las rutas de tableros.
func (a *API) SetBoards(t BoardTools) {
	b := &boardAPI{API: a, BoardTools: t}
	base := "/api/v1/orgs/{org}/boards"
	a.handle("GET "+base, a.any(b.boardList))
	a.handle("GET /api/v1/projects/{org}/{project}/issues/{number}/boards", a.any(b.issueBoards)) // boards_de_un_issue.go
	a.handle("POST "+base, b.write(b.boardCreate))
	a.handle("GET "+base+"/{number}", a.any(b.boardGet))
	a.handle("PATCH "+base+"/{number}", b.write(b.boardPatch))
	a.handle("POST "+base+"/{number}/copy", b.write(b.boardCopy))
	a.handle("POST "+base+"/{number}/my-views", b.write(b.boardMyViewCreate)) // boards_mis_vistas.go
	a.handle("PATCH "+base+"/{number}/my-views/{id}", b.write(b.boardMyViewPatch))
	a.handle("DELETE "+base+"/{number}/my-views/{id}", b.write(b.boardMyViewDelete))
	a.handle("PUT "+base+"/{number}/default-view", b.write(b.boardDefaultView))
	a.handle("GET "+base+"/{number}/status-updates", a.any(b.boardStatusList)) // boards_informes.go
	a.handle("POST "+base+"/{number}/status-updates", b.write(b.boardStatusPost))
	a.handle("DELETE "+base+"/{number}/status-updates/{id}", b.write(b.boardStatusDelete))
	a.handle("GET "+base+"/{number}/fields", a.any(b.boardFields))
	a.handle("POST "+base+"/{number}/fields", b.write(b.boardFieldCreate))
	a.handle("DELETE "+base+"/{number}/fields/{field}", b.write(b.boardFieldDelete))
	a.handle("PUT "+base+"/{number}/fields/{field}/limits", b.write(b.boardLimitsSet))
	a.handle("GET "+base+"/{number}/items", a.any(b.boardItems))
	a.handle("GET "+base+"/{number}/schedule", a.any(b.boardSchedule))
	a.handle("GET "+base+"/{number}/charts", a.any(b.boardCharts))
	a.handle("POST "+base+"/{number}/items", b.write(b.boardItemAdd))
	a.handle("POST "+base+"/{number}/items/bulk", b.write(b.boardItemsBulk))
	a.handle("POST "+base+"/{number}/items/matching", b.write(b.boardItemsMatching)) // boards_por_busqueda.go
	a.handle("DELETE "+base+"/{number}/items/{item}", b.write(b.boardItemRemove))
	a.handle("PUT "+base+"/{number}/items/{item}/values/{field}", b.write(b.boardValueSet))
	a.handle("PUT "+base+"/{number}/items/{item}/position", b.write(b.boardItemPosition))
	b.editRoutes(base) // boards_edicion.go
}

type boardJSON struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// TextVersion es la marca del título y la descripción, para editar sin pisar a otro (`text_version` en PATCH).
	TextVersion string `json:"text_version"`
	Visibility  string `json:"visibility"`
	Closed      bool   `json:"closed"`
	// ArchiveAfterDays: archiva solo lo cerrado hace más de estos días (0: no).
	ArchiveAfterDays int       `json:"archive_after_days"`
	Items            *int      `json:"items,omitempty"`
	CreatedBy        string    `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	URL              string    `json:"url"`
}

type progressJSON struct {
	ID       string  `json:"id,omitempty"`
	Title    string  `json:"title"`
	Color    string  `json:"color,omitempty"`
	StartsOn *string `json:"starts_on,omitempty"`
	EndsOn   *string `json:"ends_on,omitempty"`
	Total    int     `json:"total"`
	Closed   int     `json:"closed"`
	Percent  int     `json:"percent"`
}

type fieldOptionJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Limit       int    `json:"limit,omitempty"`        // límite de la columna; sin él no sale
	ClosesIssue bool   `json:"closes_issue,omitempty"` // llegar a esta columna cierra el issue
}

type iterationJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Days     int    `json:"days"`
	Limit    int    `json:"limit,omitempty"`
}

type boardFieldJSON struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Options    []fieldOptionJSON `json:"options,omitempty"`
	Iterations []iterationJSON   `json:"iterations,omitempty"`
	// Progress es el avance (cerrados sobre total) de cada opción o iteración, sobre los ítems que quien pide puede leer.
	Progress []progressJSON `json:"progress,omitempty"`
	// URL es la página donde se ve; va al crearlo.
	URL string `json:"url,omitempty"`
}

type ruleJSON struct {
	Trigger string `json:"trigger"`
	Field   string `json:"field"`
	Option  string `json:"option"`
}

type viewJSON struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Layout  string   `json:"layout"`
	Filter  string   `json:"filter,omitempty"`
	Sort    string   `json:"sort,omitempty"`
	Desc    bool     `json:"desc,omitempty"`
	Group   string   `json:"group,omitempty"`
	Columns []string `json:"columns,omitempty"`
	Field   string   `json:"field,omitempty"`
	Dates   string   `json:"dates,omitempty"`
	Start   string   `json:"start,omitempty"`
	Scale   string   `json:"scale,omitempty"`
	// Mine: la vista es propia de quien pide y nadie más la ve. Default: eligió abrir el tablero en ella.
	Mine    bool `json:"mine,omitempty"`
	Default bool `json:"default,omitempty"`
	// URL es la página donde se ve; va al crearlo.
	URL string `json:"url,omitempty"`
}

type boardDetailJSON struct {
	boardJSON
	Fields  []boardFieldJSON `json:"fields"`
	Views   []viewJSON       `json:"views"`
	Rules   []ruleJSON       `json:"rules"`
	Total   int              `json:"total_items"`
	ClosedN int              `json:"closed_items"`
	Hidden  int              `json:"hidden_items"`
	Builtin []string         `json:"builtin_fields"`
}

type boardIssueJSON struct {
	Project     string `json:"project"`
	Number      int    `json:"number"`
	State       string `json:"state"`
	StateReason string `json:"state_reason,omitempty"`
	Kind        string `json:"kind"`
	Type        string `json:"type,omitempty"` // tipo de issue de la organización
	// La estimación del issue, como en `issues`.
	Estimate       string         `json:"estimate,omitempty"`
	EstimatePoints *int           `json:"estimate_points,omitempty"`
	Status         string         `json:"status,omitempty"`
	Milestone      string         `json:"milestone,omitempty"`
	Assignees      []assigneeJSON `json:"assignees"`
	Labels         []labelJSON    `json:"labels"`
	URL            string         `json:"url"`
}

type valueJSON struct {
	Kind  string `json:"kind"`
	Value any    `json:"value"`
	ID    string `json:"id,omitempty"`
}

type boardItemJSON struct {
	ID      string               `json:"id"`
	Type    string               `json:"type"` // issue | draft
	Title   string               `json:"title"`
	Body    string               `json:"body,omitempty"`
	Issue   *boardIssueJSON      `json:"issue,omitempty"`
	Values  map[string]valueJSON `json:"values"`
	AddedBy string               `json:"added_by"`
	AddedAt time.Time            `json:"added_at"`
	// URL es la página donde se ve; va al crearlo.
	URL string `json:"url,omitempty"`
}

func (a *boardAPI) boardBase() string { return strings.TrimRight(a.d.BaseURL, "/") }

// boardPageURL es la página del tablero de la petición: a ella y a sus subpáginas lleva la url de lo que se crea dentro.
func (a *boardAPI) boardPageURL(r *http.Request, b boards.Board) string {
	return a.boardBase() + b.Path(r.PathValue("org"))
}

func (a *boardAPI) boardView(org store.Organization, b boards.Board) boardJSON {
	j := boardJSON{Number: b.Number, Title: b.Title, Description: b.Description, TextVersion: textVersion(b.Title, b.Description), Visibility: b.Visibility, Closed: b.Closed(), ArchiveAfterDays: b.ArchiveAfterDays, CreatedBy: b.CreatedByName,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt, URL: a.boardBase() + b.Path(org.Slug)}
	return j
}

func (a *boardAPI) failBoard(w http.ResponseWriter, err error) {
	if failLimit(w, err) {
		return
	}
	switch {
	case errors.Is(err, boards.ErrNotFound), errors.Is(err, boards.ErrItem), errors.Is(err, boards.ErrField), errors.Is(err, boards.ErrView), errors.Is(err, boards.ErrUpdate):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, boards.ErrClosed), errors.Is(err, boards.ErrAlready), errors.Is(err, boards.ErrFieldTaken), errors.Is(err, boards.ErrOptionTaken), errors.Is(err, boards.ErrDraftChanged):
		failConflict(w, "conflict", err)
	case isBoardInvalid(err):
		failCapped(w, http.StatusUnprocessableEntity, "invalid", err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func isBoardInvalid(err error) bool {
	for _, e := range []error{
		boards.ErrTitle, boards.ErrVisibility, boards.ErrPrivateOrg, boards.ErrAboveCap, boards.ErrIssue, boards.ErrDraftTitle, boards.ErrLimit, boards.ErrNotDraft, boards.ErrFieldName, boards.ErrFieldKind,
		boards.ErrOption, boards.ErrOptionName, boards.ErrColor, boards.ErrIteration, boards.ErrIterDays, boards.ErrDate, boards.ErrNumber,
		boards.ErrValue, boards.ErrLayout, boards.ErrRule, boards.ErrTrigger, boards.ErrAnchor, boards.ErrCopyTooBig, conv.ErrTooLong,
		boards.ErrBulkNone, boards.ErrBulkMax, boards.ErrBulkAction, boards.ErrBulkValue, issues.ErrStatus,
		boards.ErrViewName, boards.ErrLastView, boards.ErrScale, boards.ErrMyViewLimit, boards.ErrViewTooBig, boards.ErrNoNextIteration, boards.ErrSameIteration,
		boards.ErrStatusValue, boards.ErrStatusBody, boards.ErrStatusDates, boards.ErrMatchSearch, issues.ErrFilterTerms, boards.ErrArchiveDays,
	} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// boardOf resuelve el tablero de la ruta; sin lectura responde 404 igual que si no existiera.
func (a *boardAPI) boardOf(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, boards.Board, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err == nil {
		var n int
		if n, err = strconv.Atoi(r.PathValue("number")); err == nil {
			var b boards.Board
			if b, err = a.Boards.Get(r.Context(), org.ID, n); err == nil && a.Access.CanRead(r.Context(), c.actor, b) && !a.hiddenPublic(r.Context(), c, org, b) {
				return org, b, true
			}
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese tablero o no tienes acceso.")
	return org, boards.Board{}, false
}

// boardEditor además exige poder cambiarlo (org.project.create).
func (a *boardAPI) boardEditor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, boards.Board, bool) {
	org, b, ok := a.boardOf(w, r, c)
	if !ok {
		return org, b, false
	}
	if !a.Access.CanEdit(r.Context(), c.actor, org.ID) {
		a.deny(w, r, c, authz.OrgProjectCreate, "board", b.ID.String())
		return org, b, false
	}
	return org, b, true
}

func (a *boardAPI) boardList(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización.")
		return
	}
	all, err := a.Boards.List(r.Context(), org.ID, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := make([]boardJSON, 0, len(all))
	for _, b := range all {
		if a.Access.CanRead(r.Context(), c.actor, b) && !a.hiddenPublic(r.Context(), c, org, b) {
			j := a.boardView(org, b)
			n := b.Items
			j.Items = &n
			out = append(out, j)
		}
	}
	// Sin nada que enseñar, una organización que no se ve responde como una que no existe.
	if len(out) == 0 && !a.Access.CanEdit(r.Context(), c.actor, org.ID) && a.orgUnseen(r.Context(), c, org) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización.")
		return
	}
	if pg, good := paginate(w, r, out, func(b boardJSON) string { return strconv.Itoa(b.Number) }, seqKey); good {
		ok(w, pg)
	}
}

// hiddenPublic dice si es un tablero «público» de una organización que quien pide no ve: nada público cuelga de una privada.
func (a *boardAPI) hiddenPublic(ctx context.Context, c caller, org store.Organization, b boards.Board) bool {
	return b.Visibility == authz.VisPublic && org.Private && a.orgUnseen(ctx, c, org)
}

// orgUnseen dice si quien pide no ve la organización (la regla de internal/community/visibilidad.go); ante un fallo, no la ve.
func (a *boardAPI) orgUnseen(ctx context.Context, c caller, org store.Organization) bool {
	if a.com.Com == nil {
		return false
	}
	shown, err := a.com.Com.OrgShown(ctx, c.actor, org.ID)
	return err != nil || !shown
}

func (a *boardAPI) decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: 256 << 10, strict: true})
}

func (a *boardAPI) boardActor(c caller) conv.Actor { return c.convActor() }

func (a *boardAPI) boardCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización.")
		return
	}
	if !a.Access.CanEdit(r.Context(), c.actor, org.ID) {
		if a.orgUnseen(r.Context(), c, org) {
			fail(w, http.StatusNotFound, "not_found", "No existe esa organización.")
			return
		}
		a.deny(w, r, c, authz.OrgProjectCreate, "org", org.ID.String())
		return
	}
	var in struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	if a.refusesPublish(w, r, c, org, in.Visibility) {
		return
	}
	b, err := a.Boards.Create(r.Context(), org.ID, a.boardActor(c), boards.BoardInput{Title: in.Title, Description: in.Description, Visibility: in.Visibility})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	if b.Visibility == authz.VisPublic {
		a.published(r, c, org, b)
		a.Boards.VisibilityChanged(r.Context(), b, "", c.actor)
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.boardView(org, b))
}

func (a *boardAPI) boardGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	j := boardDetailJSON{boardJSON: a.boardView(org, b), Fields: a.fieldsJSON(d, d.Items), Views: []viewJSON{}, Rules: []ruleJSON{}, Hidden: d.Hidden,
		Builtin: boards.BuiltinNames()}
	j.Total, j.ClosedN = boards.Totals(d.Items)
	n := len(d.Items) + d.Hidden
	j.Items = &n
	if a.Access.CanKeepViews(r.Context(), c.actor, b) {
		if err := a.Boards.WithMine(r.Context(), d, c.actor.ID); err != nil {
			a.failBoard(w, err)
			return
		}
	}
	for _, v := range d.Views {
		j.Views = append(j.Views, viewView(v, d.Default))
	}
	for _, ru := range d.Rules {
		j.Rules = append(j.Rules, ruleJSON{Trigger: ru.Trigger, Field: ru.FieldID.String(), Option: ru.OptionID.String()})
	}
	ok(w, j)
}

// refusesPublish responde que no y devuelve true si se pide hacer público un tablero y quien llama no puede: la regla de la
// web (dueño de la organización) con el permiso de publicar en el token. Lo de un agente lo decide authz/marcados.go.
func (a *boardAPI) refusesPublish(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, visibility string) bool {
	if strings.TrimSpace(visibility) != authz.VisPublic || a.d.Authz.Can(r.Context(), c.actor, authz.OrgBoardPublish, authz.OrgRes(org.ID)) {
		return false
	}
	a.deny(w, r, c, authz.ProjectVisibility, "organization", org.ID.String())
	return true
}

// published anota quién hizo público un tablero.
func (a *boardAPI) published(r *http.Request, c caller, org store.Organization, b boards.Board) {
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "board.published", ResourceKind: "board", ResourceID: b.ID.String(), IP: c.ip}.By(c.actor))
}

func (a *boardAPI) boardPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Visibility  *string `json:"visibility"`
		Closed      *bool   `json:"closed"`
		ArchiveDays *int    `json:"archive_after_days"`
		TextVersion *string `json:"text_version"`
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	publishing := in.Visibility != nil && *in.Visibility != b.Visibility && strings.TrimSpace(*in.Visibility) == authz.VisPublic
	was := b.Visibility
	if publishing && a.refusesPublish(w, r, c, org, *in.Visibility) { // antes de cambiar nada
		return
	}
	if in.ArchiveDays != nil && !boards.ValidArchiveAfter(*in.ArchiveDays) { // antes de cambiar nada
		a.failBoard(w, boards.ErrArchiveDays)
		return
	}
	ctx := r.Context()
	if in.TextVersion != nil && (in.Title != nil || in.Description != nil) { // antes de cambiar nada
		if textVersion(b.Title, b.Description) != *in.TextVersion {
			failTextChanged(w)
			return
		}
		ctx = boards.WithSeen(ctx, b.Title, b.Description) // y otra vez al escribir
	}
	patch := boards.Patch{Closed: in.Closed, ArchiveDays: in.ArchiveDays}
	if in.Title != nil || in.Description != nil || in.Visibility != nil {
		bi := boards.BoardInput{Title: b.Title, Description: b.Description, Visibility: b.Visibility}
		if in.Title != nil {
			bi.Title = *in.Title
		}
		if in.Description != nil {
			bi.Description = *in.Description
		}
		if in.Visibility != nil {
			bi.Visibility = *in.Visibility
		}
		patch.Input = &bi
	}
	b, err := a.Boards.Apply(ctx, b, patch)
	if errors.Is(err, conv.ErrStale) {
		failTextChanged(w)
		return
	} else if err != nil {
		a.failBoard(w, err)
		return
	}
	if publishing {
		a.published(r, c, org, b)
	}
	a.Boards.VisibilityChanged(r.Context(), b, was, c.actor)
	ok(w, a.boardView(org, b))
}

// boardCopy crea una copia (boards.Copy): pide leer el original y poder cambiar tableros, que es lo que pide crear uno.
func (a *boardAPI) boardCopy(w http.ResponseWriter, r *http.Request, c caller) {
	org, src, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardCopyIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	b, n, err := a.Boards.Copy(r.Context(), src, a.boardActor(c), boards.CopyOptions{
		Title: in.Title, Drafts: in.Drafts, Issues: in.Issues, Readable: a.Access.Readable(r.Context(), c.actor),
	})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	j := a.boardView(org, b)
	j.Items = &n
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(j)
}

// fieldsJSON arma los campos con opciones, iteraciones y el avance de cada una sobre los ítems dados.
func (a *boardAPI) fieldsJSON(d *boards.Data, items []boards.Item) []boardFieldJSON {
	out := make([]boardFieldJSON, 0, len(d.Fields))
	for _, f := range d.Fields {
		j := boardFieldJSON{ID: f.ID.String(), Name: f.Name, Kind: f.Kind}
		for _, o := range f.Options {
			j.Options = append(j.Options, fieldOptionJSON{ID: o.ID.String(), Name: o.Name, Color: o.Color, Description: o.Description, Limit: o.Limit, ClosesIssue: o.ClosesIssue})
		}
		for _, it := range f.Iterations {
			j.Iterations = append(j.Iterations, iterationJSON{ID: it.ID.String(), Title: it.Title, StartsOn: it.Start.Format("2006-01-02"), EndsOn: it.End().Format("2006-01-02"), Days: it.Days, Limit: it.Limit})
		}
		for _, p := range d.ProgressOf(f, items) {
			pj := progressJSON{ID: p.Key, Title: p.Title, Color: p.Color, Total: p.Total, Closed: p.Closed, Percent: p.Percent()}
			if !p.Start.IsZero() {
				s, e := p.Start.Format("2006-01-02"), p.End.Format("2006-01-02")
				pj.StartsOn, pj.EndsOn = &s, &e
			}
			j.Progress = append(j.Progress, pj)
		}
		out = append(out, j)
	}
	return out
}

func (a *boardAPI) boardFields(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, map[string]any{"data": a.fieldsJSON(d, d.Items)})
}

func (a *boardAPI) boardFieldCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in struct {
		Name    string   `json:"name"`
		Kind    string   `json:"kind"`
		Options []string `json:"options"`
		Start   string   `json:"starts_on"`
		Days    int      `json:"days"`
		Count   int      `json:"count"`
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	fi := boards.FieldInput{Name: in.Name, Kind: in.Kind, IterDays: in.Days, IterCount: in.Count}
	for _, o := range in.Options {
		fi.Options = append(fi.Options, boards.OptionInput{Name: o})
	}
	if in.Start != "" {
		t, err := boards.ParseDate(in.Start)
		if err != nil {
			a.failBoard(w, campoerr.Con(err, campoerr.Dato{Field: "starts_on", Expected: expectedDay}))
			return
		}
		fi.IterStart = t
	}
	f, err := a.Boards.AddField(r.Context(), b, fi)
	if err != nil {
		if errors.Is(err, boards.ErrOptionName) { // al crear el campo los nombres van en options
			err = campoerr.Con(err, campoerr.Dato{Field: "options", Expected: "nombres de opción", Min: 1, Max: 40})
		}
		a.failBoard(w, err)
		return
	}
	d := &boards.Data{Fields: []boards.Field{f}}
	out := a.fieldsJSON(d, nil)[0]
	out.URL = a.boardPageURL(r, b) + "/ajustes"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

// fieldFrom busca un campo por id o por nombre.
func fieldFrom(d *boards.Data, ref string) (boards.Field, bool) {
	if id, err := uuid.Parse(ref); err == nil {
		return d.Field(id)
	}
	return d.FieldByName(ref)
}

func (a *boardAPI) boardFieldDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, nil)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	f, found := fieldFrom(d, r.PathValue("field"))
	if !found {
		a.failBoard(w, boards.ErrField)
		return
	}
	a.deletePart(w, r, c, b, boards.PartField, f.ID)
}

func (a *boardAPI) itemView(org store.Organization, d *boards.Data, it boards.Item) boardItemJSON {
	j := boardItemJSON{ID: it.ID.String(), Type: "issue", Title: it.Title, Values: map[string]valueJSON{}, AddedBy: it.AddedBy, AddedAt: it.AddedAt}
	if it.Draft {
		j.Type, j.Body = "draft", it.Body
	} else {
		ij := &boardIssueJSON{Project: it.ProjectSlug, Number: it.Number, State: it.State, StateReason: it.CloseReason, Kind: it.Kind, Type: it.Type, Milestone: it.Milestone,
			Estimate: it.EstimateLabel, EstimatePoints: it.Estimate,
			Assignees: []assigneeJSON{}, Labels: []labelJSON{}, URL: a.boardBase() + it.Path(org.Slug)}
		if it.State == "open" {
			ij.Status = it.Status
		}
		for _, as := range it.Assignees {
			ij.Assignees = append(ij.Assignees, assigneeJSON{Handle: as.Name, Kind: kindOf(as.Kind)})
		}
		for _, l := range it.Labels {
			ij.Labels = append(ij.Labels, labelJSON{Name: l.Name, Color: l.Color})
		}
		j.Issue = ij
	}
	for _, f := range d.Fields {
		v, has := it.Values[f.ID]
		if !has {
			continue
		}
		vj := valueJSON{Kind: f.Kind}
		switch f.Kind {
		case boards.KindText:
			vj.Value = v.Text
		case boards.KindNumber:
			vj.Value = v.Number
		case boards.KindDate:
			vj.Value = v.Date.Format("2006-01-02")
		case boards.KindSelect:
			if o, ok := f.Option(v.OptionID); ok {
				vj.Value, vj.ID = o.Name, o.ID.String()
			}
		case boards.KindIteration:
			if i, ok := f.Iteration(v.IterationID); ok {
				vj.Value, vj.ID = i.Title, i.ID.String()
			}
		}
		j.Values[f.Name] = vj
	}
	return j
}

func (a *boardAPI) boardItems(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	items := d.Apply(a.Boards.CurrentNames(r.Context(), boards.ParseFilter(r.URL.Query().Get("q"), d.Fields)), a.Boards.Today())
	order := r.URL.Query().Get("order")
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "order", order, []string{"asc", "desc"}) {
		return
	}
	if s := r.URL.Query().Get("sort"); s != "" {
		key, found := boards.SortKey(d.Fields, s)
		if !found {
			failChoice(w, http.StatusUnprocessableEntity, "invalid", "sort", boards.SortNames(d.Fields))
			return
		}
		d.Sort(items, key, order == "desc")
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(len(items)))
	out := make([]boardItemJSON, 0, len(items))
	for _, it := range items {
		out = append(out, a.itemView(org, d, it))
	}
	if pg, good := paginate(w, r, out, func(i boardItemJSON) string { return i.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *boardAPI) boardItemAdd(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in struct {
		Issue string `json:"issue"` // «proyecto#12»
		Draft *struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		} `json:"draft"`
		Values map[string]any `json:"values"` // campo (nombre o id) → valor (boards_valores.go)
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	values, good := a.checkValues(w, r, b, in.Values)
	if !good {
		return
	}
	ctx := r.Context()
	actor := a.boardActor(c)
	nv := make([]boards.NewValue, len(values))
	for i, v := range values {
		nv[i] = boards.NewValue{Field: v.field.ID, Raw: v.raw}
	}
	var id uuid.UUID
	var err error
	switch {
	case in.Draft != nil:
		id, err = a.Boards.AddDraft(ctx, b, in.Draft.Title, in.Draft.Body, actor, nv...)
	case in.Issue != "":
		ps, perr := a.d.Authz.VisibleProjects(ctx, c.actor)
		if perr != nil {
			a.failBoard(w, perr)
			return
		}
		mine := ps[:0:0]
		for _, p := range ps {
			if p.OrgID == org.ID {
				mine = append(mine, p)
			}
		}
		ms, serr := a.Boards.SearchIssues(ctx, mine, in.Issue, 2)
		if serr != nil {
			a.failBoard(w, serr)
			return
		}
		if len(ms) != 1 || !strings.Contains(in.Issue, "#") && !strings.Contains(in.Issue, "/issues/") {
			failField(w, http.StatusUnprocessableEntity, "invalid", "Indica el issue como proyecto#12; "+boards.ErrIssue.Error()+" o no puedes leerlo.", boards.ErrIssue)
			return
		}
		id, err = a.Boards.AddIssue(ctx, b, ms[0].ProjectID, ms[0].Number, actor, nv...)
	default:
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Pasa «issue» (proyecto#12) o «draft» ({title, body}).",
			campoerr.Dato{Field: "issue", Expected: "proyecto#12, o draft con {title, body}"})
		return
	}
	if err != nil {
		a.failBoard(w, err)
		return
	}
	// El ítem y sus valores ya están guardados: si cerrar el issue falla, se responde con el ítem, que dice que sigue abierto.
	for _, v := range values {
		arrival, closes, err := a.Boards.Arrived(ctx, b, a.Access.Readable(ctx, c.actor), id, v.field.ID, v.raw)
		if err == nil && closes {
			err = a.closeArrived(ctx, c, b, arrival)
		}
		if err != nil {
			slog.ErrorContext(ctx, "tableros: cerrar el issue del ítem añadido", "item", id, "error", err)
		}
	}
	d, err := a.Boards.Load(ctx, b, nil)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	for _, it := range d.Items {
		if it.ID == id {
			w.WriteHeader(http.StatusCreated)
			j := a.itemView(org, d, it)
			j.URL = a.boardPageURL(r, b)
			_ = json.NewEncoder(w).Encode(j)
			return
		}
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": id.String(), "url": a.boardPageURL(r, b)})
}

// itemFor es el ítem de la ruta. El de un proyecto que quien llama no puede leer no existe para él, igual que en la lista.
func (a *boardAPI) itemFor(w http.ResponseWriter, r *http.Request, c caller, b boards.Board) (uuid.UUID, bool) {
	id, err := a.itemByRef(r.Context(), c, b, r.PathValue("item"))
	if err != nil {
		a.failBoard(w, err)
		return uuid.Nil, false
	}
	it, err := a.Boards.ItemRow(r.Context(), b, id)
	if err != nil {
		a.failBoard(w, err)
		return uuid.Nil, false
	}
	if it.ProjectID != nil {
		p, err := a.d.Q.GetProjectByID(r.Context(), *it.ProjectID)
		if err != nil || !a.can(r.Context(), c, authz.ProjectRead, p) {
			a.failBoard(w, boards.ErrItem)
			return uuid.Nil, false
		}
	}
	return id, true
}

func (a *boardAPI) boardItemRemove(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	id, good := a.itemFor(w, r, c, b)
	if !good {
		return
	}
	if err := a.Boards.Remove(r.Context(), b, c.actor, id); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// boardValueSet pone el valor de un campo en un ítem: {"value": "Alta"} (texto, número, fecha AAAA-MM-DD, nombre de la opción
// o de la iteración). Un valor nulo o vacío lo quita.
func (a *boardAPI) boardValueSet(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in struct {
		Value any `json:"value"`
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	raw, good := boardRaw(in.Value)
	if !good {
		failField(w, http.StatusUnprocessableEntity, "invalid", boards.ErrValue.Error(), boards.ErrValue)
		return
	}
	item, good := a.itemFor(w, r, c, b)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, nil)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	f, found := fieldFrom(d, r.PathValue("field"))
	if !found {
		a.failBoard(w, noField(d, r.PathValue("field")))
		return
	}
	if err := a.putValue(r.Context(), c, b, item, f, raw); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// boardItemPosition coloca un ítem en el orden manual del tablero: {"before": "<id de ítem>"} lo deja justo antes de ese ítem y
// {"after": "<id de ítem>"} justo después. No se manda una posición numérica: el servidor la calcula entre el ítem de referencia y
// su vecino, así dos reordenaciones a la vez no se pisan. Si el ítem de referencia ya no está, el ítem se queda donde estaba.
func (a *boardAPI) boardItemPosition(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in struct {
		Before string `json:"before"`
		After  string `json:"after"`
	}
	if !a.decodeBody(w, r, &in) {
		return
	}
	item, good := a.itemFor(w, r, c, b)
	if !good {
		return
	}
	var before, after uuid.UUID
	var err error
	if in.Before != "" {
		if before, err = a.itemByRef(r.Context(), c, b, in.Before); err != nil {
			a.failBoard(w, boards.ErrAnchor)
			return
		}
	}
	if in.After != "" {
		if after, err = a.itemByRef(r.Context(), c, b, in.After); err != nil {
			a.failBoard(w, boards.ErrAnchor)
			return
		}
	}
	if before == uuid.Nil && after == uuid.Nil {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Indica «before» o «after» con el id de otro ítem del tablero.",
			campoerr.Dato{Field: "before", Expected: "el id de otro ítem, en before o en after"})
		return
	}
	if err := a.Boards.Reorder(r.Context(), b, item, before, after); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
