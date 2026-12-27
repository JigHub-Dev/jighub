package api

// Buscar y reemplazar en varios proyectos de una organización (docs/diseno/CAMBIOS-EN-LOTE.md): una propuesta por proyecto y el
// estado de todas. Cada proyecto pasa por GET o POST …/replace (reemplazar.go) como si llegara solo, con la credencial de quien
// pide, así que aquí no se decide nada sobre lo que puede escribir: solo se exige poder entrar en cada uno.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
)

const (
	replaceBatchPath = "/api/v1/orgs/{org}/replace"
	replaceListPath  = "/api/v1/orgs/{org}/replacements"
	maxReplaceKey    = 100
	// previewBudget es cuánto dura la vista previa de varios: pasado, no se empieza otro proyecto.
	previewBudget = 20 * time.Second
	notWritable   = "No existe o no puedes escribir en él."
)

func (a *API) registerReplaceBatch() {
	a.handle("GET "+replaceBatchPath, a.need(a.replaceBatchPreview))
	a.handle("POST "+replaceBatchPath, a.need(a.replaceBatchApply))
	a.handle("GET "+replaceListPath, a.need(a.replaceBatchList))
	a.handle("GET "+replaceListPath+"/{batch}", a.need(a.replaceBatchGet))
}

type replaceBatchProject struct {
	Project string `json:"project"`
	// BaseTx es el @N de la vista previa de ese proyecto.
	BaseTx uint64 `json:"base_tx"`
}

type replaceBatchIn struct {
	Find string `json:"find"`
	With string `json:"with"`
	// Mode: "" (texto tal cual), "wildcard" o "regex".
	Mode       string                `json:"mode,omitempty"`
	IgnoreCase bool                  `json:"ignore_case,omitempty"`
	Word       bool                  `json:"word,omitempty"`
	Paths      []string              `json:"paths,omitempty"`
	Exclude    []string              `json:"exclude,omitempty"`
	Projects   []replaceBatchProject `json:"projects"`
	Motive     string                `json:"motive,omitempty"`
	Notes      string                `json:"notes,omitempty"`
	// Key repite un lote: lo ya propuesto no se repite y se intenta lo demás.
	Key string `json:"key,omitempty"`
}

type replaceBatchItemJSON struct {
	Project string `json:"project"`
	// State: proposed, empty, failed o pending (en la vista previa, "" si hay algo que cambiar).
	State    string `json:"state,omitempty"`
	BaseTx   uint64 `json:"base_tx,omitempty"`
	Files    int    `json:"files"`
	Matches  int    `json:"matches,omitempty"`
	Proposal int    `json:"proposal,omitempty"`
	// ProposalState: open, merged o closed, al leer el lote.
	ProposalState string `json:"proposal_state,omitempty"`
	URL           string `json:"url,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

type replaceBatchPreviewJSON struct {
	Results []replaceBatchItemJSON `json:"results"`
}

type replaceBatchJSON struct {
	Batch string `json:"batch"`
	// Key solo va al aplicar: con ella se repite el lote.
	Key     string                 `json:"key,omitempty"`
	Title   string                 `json:"title"`
	Created string                 `json:"created_at,omitempty"`
	Pending int                    `json:"pending"`
	Results []replaceBatchItemJSON `json:"results"`
}

type replaceBatchRowJSON struct {
	Batch    string `json:"batch"`
	Title    string `json:"title"`
	Created  string `json:"created_at"`
	Projects int    `json:"projects"`
	Open     int    `json:"open"`
	Merged   int    `json:"merged"`
	Closed   int    `json:"closed"`
	Pending  int    `json:"pending"`
	Failed   int    `json:"failed"`
}

type replaceBatchListJSON struct {
	Batches []replaceBatchRowJSON `json:"batches"`
}

// replaceTarget es un proyecto pedido, ya encontrado.
type replaceTarget struct {
	p    store.Project
	base uint64
}

// replaceTargets separa los proyectos en los que quien pide puede escribir de los demás, que contestan todos igual.
func (a *API) replaceTargets(w http.ResponseWriter, r *http.Request, c caller, asked []replaceBatchProject) (store.Organization, []replaceTarget, []replaceBatchItemJSON, bool) {
	ctx := r.Context()
	var org store.Organization
	if len(asked) == 0 || len(asked) > reemplazo.MaxBatchProjects {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Van de 1 a "+strconv.Itoa(reemplazo.MaxBatchProjects)+" proyectos.")
		return org, nil, nil, false
	}
	if a.dispatch == nil || a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return org, nil, nil, false
	}
	org, orgErr := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	var targets []replaceTarget
	var refused []replaceBatchItemJSON
	seen, taken := map[string]bool{}, map[uuid.UUID]bool{}
	for _, x := range asked {
		name := strings.TrimPrefix(strings.TrimSpace(x.Project), r.PathValue("org")+"/")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		var p store.Project
		err := orgErr
		if err == nil {
			p, err = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: name})
		}
		if err != nil || !a.can(ctx, c, authz.ProjectLand, p) {
			refused = append(refused, replaceBatchItemJSON{Project: name, State: reemplazo.StateFailed, Detail: notWritable})
			continue
		}
		if taken[p.ID] { // pedido dos veces con otra escritura del nombre
			continue
		}
		taken[p.ID] = true
		targets = append(targets, replaceTarget{p: p, base: x.BaseTx})
	}
	if len(targets) == 0 {
		a.deny(w, r, c, authz.ProjectLand, "organization", r.PathValue("org"))
		return org, nil, nil, false
	}
	return org, targets, refused, true
}

// replaceRecorder recoge entera la respuesta de un proyecto: la acotan los topes de reemplazo.
type replaceRecorder struct {
	h      http.Header
	status int
	body   bytes.Buffer
}

func (x *replaceRecorder) Header() http.Header { return x.h }
func (x *replaceRecorder) WriteHeader(status int) {
	if x.status == 0 {
		x.status = status
	}
}
func (x *replaceRecorder) Write(p []byte) (int, error) { return x.body.Write(p) }

// replaceInner hace GET o POST …/replace de un proyecto por la puerta de siempre.
func (a *API) replaceInner(r *http.Request, c caller, method, org, project string, q url.Values, body any) (int, []byte) {
	u := &url.URL{Path: "/api/v1/projects/" + org + "/" + project + "/replace", RawQuery: q.Encode()}
	inner := r.Clone(eachPays(r.Context()))
	inner.Method, inner.URL, inner.RequestURI = method, u, u.RequestURI()
	inner.Body, inner.ContentLength = http.NoBody, 0
	for _, k := range []string{"If-Match", "If-None-Match", "If-Modified-Since", "Range", "Content-Type", "Content-Length", "Idempotency-Key", "Accept-Encoding"} {
		inner.Header.Del(k)
	}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return http.StatusInternalServerError, nil
		}
		inner.Body, inner.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
		inner.Header.Set("Content-Type", "application/json")
	}
	// Desde /mcp las llamadas de dentro no gastan cupo: aquí cada proyecto gasta una petición, como por HTTP.
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal && c.token != nil {
		if got := a.spend(*c.token, c.payer, c.payerOrg); !got.ok {
			wait := strconv.Itoa(max(int(time.Until(got.reset).Seconds())+1, 1))
			msg, _ := json.Marshal(got.over + " Espera " + wait + " s.")
			return http.StatusTooManyRequests, []byte(`{"error":{"code":"rate_limited","message":` + string(msg) + `}}`)
		}
	}
	rec := &replaceRecorder{h: http.Header{}}
	a.dispatch.ServeHTTP(rec, inner)
	return max(rec.status, http.StatusOK), rec.body.Bytes()
}

// innerMessage es el porqué de una respuesta de error.
func innerMessage(body []byte) (code, msg string) {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error.Message == "" {
		return "", "No se pudo completar en este proyecto."
	}
	return e.Error.Code, e.Error.Message
}

func (a *API) replaceBatchPreview(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	if !q.Has("with") || q.Get("find") == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Faltan find y with (with vacío quita lo que se busca).")
		return
	}
	var asked []replaceBatchProject
	for _, name := range q["project"] {
		asked = append(asked, replaceBatchProject{Project: name})
	}
	org, targets, refused, good := a.replaceTargets(w, r, c, asked)
	if !good {
		return
	}
	each := url.Values{"propose": {"true"}}
	for _, k := range []string{"find", "with", "mode", "ignore_case", "word", "path", "exclude"} {
		if v, ok := q[k]; ok {
			each[k] = v
		}
	}
	out := replaceBatchPreviewJSON{Results: make([]replaceBatchItemJSON, 0, len(targets)+len(refused))}
	start, stopped := time.Now(), false
	for _, t := range targets {
		item := replaceBatchItemJSON{Project: t.p.Slug}
		if stopped || time.Since(start) > previewBudget {
			item.State, item.Detail = reemplazo.StatePending, "No dio tiempo: pide la vista previa de menos proyectos."
			out.Results = append(out.Results, item)
			continue
		}
		status, body := a.replaceInner(r, c, http.MethodGet, org.Slug, t.p.Slug, each, nil)
		var x replaceOut
		switch {
		case status == http.StatusOK && json.Unmarshal(body, &x) == nil:
			item.BaseTx, item.Files, item.Matches, item.Detail = x.BaseTx, len(x.Files), x.Matches, x.Incomplete
			if x.Incomplete == "" {
				skipped := make([]reemplazo.Skip, len(x.Skipped))
				for i, s := range x.Skipped {
					skipped[i] = reemplazo.Skip(s)
				}
				item.Detail = reemplazo.SkippedNote(skipped, x.MoreSkipped)
			}
			switch {
			case x.Incomplete != "":
				item.State = reemplazo.StateFailed
			case len(x.Files) == 0:
				item.State = reemplazo.StateEmpty
			}
		default:
			item.State = reemplazo.StateFailed
			_, item.Detail = innerMessage(body)
			item.Detail = said(w, item.Detail)
			stopped = status == http.StatusTooManyRequests
		}
		out.Results = append(out.Results, item)
	}
	out.Results = append(out.Results, refused...)
	okDiff(w, out)
}

// replaceProposal propone en un proyecto por su propia ruta, con room archivos como mucho. stop: se agotó el cupo y no sirve
// seguir ahora.
func (a *API) replaceProposal(r *http.Request, c caller, org string, in replaceBatchIn, t reemplazo.Target, room int) (it reemplazo.Item, stop bool) {
	r = r.WithContext(context.WithValue(r.Context(), batchRoom{}, room))
	status, body := a.replaceInner(r, c, http.MethodPost, org, t.Slug, nil, replaceIn{BaseTx: t.BaseTx, Find: in.Find, With: in.With,
		Mode: in.Mode, IgnoreCase: in.IgnoreCase, Word: in.Word, Paths: in.Paths, Exclude: in.Exclude, Motive: in.Motive, Notes: in.Notes, Propose: true})
	it = reemplazo.Item{BaseTx: t.BaseTx, State: reemplazo.StateFailed}
	var x commitOut
	if status < 300 {
		if json.Unmarshal(body, &x) != nil || x.Proposal == 0 {
			it.Detail = "No se pudo confirmar la propuesta: mira las propuestas del proyecto."
			return it, false
		}
		it.State, it.Proposal, it.Files = reemplazo.StateProposed, x.Proposal, x.Files
		return it, false
	}
	code, msg := innerMessage(body)
	switch {
	case code == "nothing_to_change":
		it.State = reemplazo.StateEmpty
	case status == http.StatusTooManyRequests:
		it.State, it.Detail = reemplazo.StatePending, msg
		return it, true
	default:
		it.Detail = msg
	}
	return it, false
}

func (a *API) replaceBatchApply(w http.ResponseWriter, r *http.Request, c caller) {
	var in replaceBatchIn
	if !decodeBody(w, r, &in) {
		return
	}
	o := reemplazo.Options{Find: in.Find, With: in.With, Mode: in.Mode, IgnoreCase: in.IgnoreCase, Word: in.Word, Paths: in.Paths, Exclude: in.Exclude}
	if _, err := reemplazo.Compile(r.Context(), o); err != nil {
		a.failReplace(w, r, err)
		return
	}
	in.Motive = strings.TrimSpace(in.Motive)
	if in.Motive == "" {
		in.Motive = o.MotiveEn(a.accountLanguage(r, c))
	}
	if len([]rune(in.Motive)) > 200 || strings.ContainsAny(in.Motive, "\r\n") {
		fail(w, http.StatusUnprocessableEntity, "invalid", "motive es una línea de hasta 200 caracteres.")
		return
	}
	if len(in.Key) > maxReplaceKey {
		fail(w, http.StatusUnprocessableEntity, "invalid", "key admite hasta "+strconv.Itoa(maxReplaceKey)+" caracteres.")
		return
	}
	if slices.ContainsFunc(in.Projects, func(x replaceBatchProject) bool { return x.BaseTx == 0 || x.BaseTx > math.MaxInt64 }) {
		fail(w, http.StatusUnprocessableEntity, "base_required", "Cada proyecto lleva base_tx: el @N de su vista previa. No se escribió nada.")
		return
	}
	org, found, refused, good := a.replaceTargets(w, r, c, in.Projects)
	if !good {
		return
	}
	if in.Key == "" {
		in.Key = uuid.NewString()
	}
	ctx := r.Context()
	batch := reemplazo.BatchID(org.ID, c.actor.ID, in.Key, o)
	release, free := reemplazo.Claim(batch)
	if !free {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusConflict, "request_in_progress", "Ese lote todavía se está atendiendo. Espera unos segundos y repítelo.")
		return
	}
	defer release()
	before, err := reemplazo.Rows(ctx, a.t.SearchDB, org.ID, batch)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el lote. No se escribió nada.")
		return
	}
	items := make([]reemplazo.Item, len(before))
	for i, row := range before {
		items[i] = row.Item
	}
	targets := make([]reemplazo.Target, len(found))
	slugs := map[uuid.UUID]store.Project{}
	for i, t := range found {
		targets[i] = reemplazo.Target{Project: t.p.ID, Slug: t.p.Slug, BaseTx: t.base}
		slugs[t.p.ID] = t.p
	}
	done, err := reemplazo.RunBatch(ctx, targets, items,
		func(_ context.Context, t reemplazo.Target, room int) (reemplazo.Item, bool) {
			return a.replaceProposal(r, c, org.Slug, in, t, room)
		},
		func(ctx context.Context, it reemplazo.Item) error {
			return reemplazo.SaveItem(ctx, a.t.SearchDB, batch, in.Motive, it)
		})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo anotar el lote: las propuestas ya creadas están en sus proyectos.")
		return
	}
	out := replaceBatchJSON{Batch: batch.String(), Key: in.Key, Title: in.Motive, Results: make([]replaceBatchItemJSON, 0, len(done)+len(refused))}
	for _, it := range done {
		out.Results = append(out.Results, a.replaceItemJSON(org, slugs[it.Project], it, ""))
		if it.State == reemplazo.StatePending {
			out.Pending++
		}
	}
	out.Results = append(out.Results, refused...)
	writeReplaceBatch(w, out)
}

func writeReplaceBatch(w http.ResponseWriter, out replaceBatchJSON) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) replaceItemJSON(org store.Organization, p store.Project, it reemplazo.Item, proposalState string) replaceBatchItemJSON {
	x := replaceBatchItemJSON{Project: it.Slug, State: it.State, BaseTx: it.BaseTx, Files: it.Files, Proposal: it.Proposal, ProposalState: proposalState, Detail: it.Detail}
	if it.Proposal != 0 {
		x.URL = a.base(org, p) + "/propuestas/" + strconv.Itoa(it.Proposal)
	}
	return x
}

// replaceReadable son las filas de la organización que quien pide puede ver: las de proyectos que puede leer y, sin propuesta,
// solo de aquellos en los que puede escribir (reemplazo.Row).
func (a *API) replaceReadable(w http.ResponseWriter, r *http.Request, c caller, batch uuid.UUID) (store.Organization, []reemplazo.Row, map[uuid.UUID]store.Project, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || a.t.SearchDB == nil {
		return org, nil, nil, true // como una organización sin lotes
	}
	rows, err := reemplazo.Rows(ctx, a.t.SearchDB, org.ID, batch)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los lotes.")
		return org, nil, nil, false
	}
	projects, denied, writes := map[uuid.UUID]store.Project{}, map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	out := rows[:0]
	for _, row := range rows {
		if _, ok := projects[row.Project]; !ok && !denied[row.Project] {
			p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: row.Slug})
			if err == nil && a.can(ctx, c, authz.ProjectRead, p) {
				projects[row.Project], writes[row.Project] = p, a.can(ctx, c, authz.ProjectLand, p)
			} else {
				denied[row.Project] = true
			}
		}
		if _, ok := projects[row.Project]; ok && (row.ProposalState != "" || writes[row.Project]) {
			out = append(out, row)
		}
	}
	return org, out, projects, true
}

func (a *API) replaceBatchList(w http.ResponseWriter, r *http.Request, c caller) {
	_, rows, _, good := a.replaceReadable(w, r, c, uuid.Nil)
	if !good {
		return
	}
	out := replaceBatchListJSON{Batches: []replaceBatchRowJSON{}}
	at := map[uuid.UUID]int{}
	for _, row := range rows {
		i, ok := at[row.Batch]
		if !ok {
			i = len(out.Batches)
			at[row.Batch] = i
			out.Batches = append(out.Batches, replaceBatchRowJSON{Batch: row.Batch.String(), Title: row.Title, Created: row.Created.UTC().Format(time.RFC3339)})
		}
		b := &out.Batches[i]
		b.Projects++
		switch {
		case row.ProposalState == "open":
			b.Open++
		case row.ProposalState == "merged":
			b.Merged++
		case row.ProposalState == "closed":
			b.Closed++
		case row.State == reemplazo.StatePending:
			b.Pending++
		case row.State == reemplazo.StateFailed:
			b.Failed++
		}
	}
	okDiff(w, out)
}

func (a *API) replaceBatchGet(w http.ResponseWriter, r *http.Request, c caller) {
	id, err := uuid.Parse(r.PathValue("batch"))
	if err != nil || id == uuid.Nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese lote.")
		return
	}
	org, rows, projects, good := a.replaceReadable(w, r, c, id)
	if !good {
		return
	}
	if len(rows) == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese lote.")
		return
	}
	out := replaceBatchJSON{Batch: id.String(), Title: rows[0].Title, Created: rows[0].Created.UTC().Format(time.RFC3339), Results: []replaceBatchItemJSON{}}
	for _, row := range rows {
		out.Results = append(out.Results, a.replaceItemJSON(org, projects[row.Project], row.Item, row.ProposalState))
		if row.State == reemplazo.StatePending {
			out.Pending++
		}
	}
	okDiff(w, out)
}

func init() {
	docs["GET "+replaceBatchPath] = opDoc{Tag: tCodigo, Summary: "Vista previa de reemplazar en varios proyectos", Perm: authz.ProjectLand, Resp: replaceBatchPreviewJSON{},
		Query: []Param{
			{Name: "find", In: "query", Type: "string", Required: true, Desc: "El texto que se busca, o un patrón según `mode`."},
			{Name: "mode", In: "query", Type: "string", Desc: "`wildcard` o `regex`, como en `GET …/replace`."},
			{Name: "with", In: "query", Type: "string", Required: true, Desc: "Por qué se cambia; vacío quita lo buscado."},
			{Name: "project", In: "query", Type: "string", Required: true, Desc: "Un proyecto de la organización (repetible, hasta 20)."},
			{Name: "ignore_case", In: "query", Type: "boolean", Desc: "Sin distinguir mayúsculas."},
			{Name: "word", In: "query", Type: "boolean", Desc: "Solo como palabra entera."},
			{Name: "path", In: "query", Type: "string", Desc: "Solo estas rutas (repetible)."},
			{Name: "exclude", In: "query", Type: "string", Desc: "Rutas que se dejan (repetible)."},
		},
		Desc: "Cuántos archivos y coincidencias cambiarían en cada proyecto, y sobre qué @N. No escribe. Cada proyecto es un `GET …/replace` (con su diff ahí) con tu credencial. Solo entran proyectos en los que puedes escribir."}
	docs["POST "+replaceBatchPath] = opDoc{Tag: tProps, Summary: "Reemplazar en varios proyectos", Perm: authz.ProjectLand, Body: replaceBatchIn{}, Resp: replaceBatchJSON{}, Status: 201,
		Desc: "Una **propuesta por proyecto** (nunca entra directo al tronco), cada una con las comprobaciones de `POST …/replace`. Cada proyecto lleva el `base_tx` de su vista previa. Lo que falla en uno no corta los demás. Si no da tiempo o se agota un cupo, quedan `pending`: repite con la misma `key`, que no repite lo ya propuesto (con otro texto o rutas es otro lote). Hasta 20 proyectos y 1000 archivos por lote."}
	docs["GET "+replaceListPath] = opDoc{Tag: tProps, Summary: "Lotes de reemplazo de la organización", Perm: authz.ProjectRead, Resp: replaceBatchListJSON{},
		Desc: "Los lotes más recientes, con cuántas propuestas siguen abiertas, entraron o se cerraron. Solo cuenta los proyectos que puedes leer; lo que no llegó a proponerse, solo donde puedes escribir."}
	docs["GET "+replaceListPath+"/{batch}"] = opDoc{Tag: tProps, Summary: "Estado de un lote de reemplazo", Perm: authz.ProjectRead, Resp: replaceBatchJSON{},
		Desc: "Cada proyecto del lote con su propuesta y en qué está ahora. Solo los proyectos que puedes leer; lo que no llegó a proponerse, solo donde puedes escribir."}
}
