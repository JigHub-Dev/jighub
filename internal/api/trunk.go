package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/review"
	"jighub/internal/store"
)

// SetTools registra las rutas de tronco, cambios, código, enjambre, verificación, notificaciones y webhooks.
func (a *API) SetTools(t Tools) {
	a.t = t
	b := "/api/v1/projects/{org}/{project}"
	// Tronco y cambios (@N).
	a.handle("GET "+b+"/trunk", a.any(a.trunkState))
	a.handle("GET "+b+"/changes", a.any(a.changeList))
	a.handle("GET "+b+"/changes/{tx}", a.any(a.changeGet))
	a.handle("GET "+b+"/changes/{tx}/diff", a.any(a.changeDiff))
	a.handle("POST "+b+"/changes/{tx}/revert", a.need(a.changeRevert))
	a.handle("POST "+b+"/reverts", a.need(a.revertMany))
	a.handle("GET "+b+"/changes/{tx}/graft", a.need(a.graftList))
	a.handle("POST "+b+"/changes/{tx}/graft", a.need(a.changeGraft))
	a.registerCommits() // commits.go: escribir archivos
	a.handle("GET "+b+"/compare", a.any(a.compare))
	// La capa de jighub sobre un @N: descripción, conversación, etiquetas y revisión.
	a.handle("PUT "+b+"/changes/{tx}/description", a.need(a.changeDescribe))
	a.handle("GET "+b+"/changes/{tx}/comments", a.any(a.changeComments))
	a.handle("POST "+b+"/changes/{tx}/comments", a.need(a.changeComment))
	a.handle("PATCH "+b+"/changes/{tx}/comments/{id}", a.need(a.changeCommentEdit)) // comentarios_editar.go
	a.handle("PUT "+b+"/changes/{tx}/labels/{label}", a.need(a.changeLabelPut))
	a.handle("DELETE "+b+"/changes/{tx}/labels/{label}", a.need(a.changeLabelDelete))
	a.handle("GET "+b+"/changes/{tx}/reviews", a.any(a.reviewList))
	a.handle("POST "+b+"/changes/{tx}/reviews", a.need(a.reviewAdd))
	a.handle("POST "+b+"/reviews/{id}/resolve", a.need(a.reviewResolve))
	// Código.
	a.handle("GET "+b+"/tree", a.any(a.tree))
	a.handle("GET "+b+"/file", a.any(a.file))
	a.handle("GET "+b+"/blame", a.any(a.blame))
	a.handle("GET "+b+"/line-history", a.any(a.lineHistory))
	a.handle("GET "+b+"/text-history", a.any(a.textHistory))
	a.handle("GET "+b+"/path-authors", a.any(a.pathAuthors))
	a.registerSymbols()
	// Etiquetas del proyecto.
	a.handle("GET "+b+"/labels", a.any(a.labelList))
	a.handle("POST "+b+"/labels", a.need(a.labelCreate))
	a.handle("PATCH "+b+"/labels/{label}", a.need(a.labelPatch))
	a.handle("DELETE "+b+"/labels/{label}", a.need(a.labelDelete))
	a.handle("POST "+b+"/labels/defaults", a.need(a.labelAddDefaults))
	a.handle("POST "+b+"/labels/{label}/merge", a.need(a.labelMerge))
	// Enjambre, verificación y eventos.
	a.handle("GET "+b+"/swarm", a.any(a.swarm))
	a.handle("GET "+b+"/verification", a.any(a.verification))
	a.handle("GET "+b+"/verification/runs", a.any(a.verifyRuns))
	a.handle("GET "+b+"/approvals", a.any(a.approvals))
	a.handle("POST "+b+"/approvals/{id}/approve", a.need(a.approvalApprove))
	a.handle("POST "+b+"/approvals/{id}/reject", a.need(a.approvalReject))
	a.handle("GET "+b+"/events", a.any(a.events))
	// Notificaciones de quien llama.
	a.handle("GET /api/v1/user/notifications", a.need(a.notifications))
	a.handle("PUT /api/v1/user/notifications/{id}", a.need(a.markNotification)) // notificaciones_marcar.go
	a.handle("GET /api/v1/user/subscriptions", a.need(a.mySubscriptions))       // suscripciones.go
	a.handle("GET /api/v1/user/subscriptions/projects", a.need(a.myWatchedProjects))
	// Webhooks del proyecto.
	a.webhookRoutes()
	a.auditStreamRoutes()
	// Lo borrado del proyecto (borrado.go).
	a.trashRoutes()
	// Dependencias y avisos de fallos (dependencias.go).
	a.registerDependencies()
	// Resultados de análisis: SARIF y cobertura (analisis.go).
	a.registerAnalysis()
}

// ---- errores de jigd ----

func (a *API) failJD(w http.ResponseWriter, err error) {
	var shut *jigd.ClosedGate
	switch {
	case errors.As(err, &shut):
		fail(w, http.StatusForbidden, "cannot_land_now", shut.Motivo)
	case jigd.IsNotFound(err):
		fail(w, http.StatusNotFound, "not_found", "No existe eso en el tronco.")
	case jigd.IsUnsupportedFile(err):
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Ese archivo no se puede leer como texto o es demasiado grande.")
	case errors.Is(err, jigd.ErrUnavailable):
		fail(w, http.StatusServiceUnavailable, "unavailable", "jigd no responde ahora; reintenta en unos segundos.")
	default:
		var je *jigd.Error
		if errors.As(err, &je) && (je.Code == "InvalidArgument" || je.Code == "Invalid") {
			fail(w, http.StatusUnprocessableEntity, "invalid", jigd.Plain(err))
			return
		}
		fail(w, http.StatusBadGateway, "upstream_error", "jigd contestó con un error.")
	}
}

// txParam lee el {tx} de la ruta (acepta «12» y «@12»).
func txParam(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	raw := strings.TrimPrefix(r.PathValue("tx"), "@")
	tx, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || tx == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return 0, false
	}
	return tx, true
}

// refParam lee ?ref=: vacío o «tip» es la punta (0); «12» o «@12» es ese cambio.
func refParam(w http.ResponseWriter, r *http.Request) (tx uint64, fixed, ok bool) {
	ref := strings.TrimPrefix(r.URL.Query().Get("ref"), "@")
	if ref == "" || ref == "tip" {
		return 0, false, true
	}
	n, err := strconv.ParseUint(ref, 10, 64)
	if err != nil || n == 0 {
		fail(w, http.StatusBadRequest, "invalid_request", "ref debe ser «tip» o un número de cambio (12 o @12).")
		return 0, false, false
	}
	return n, true, true
}

// cleanPath normaliza una ruta relativa del árbol; rechaza «..» y rutas absolutas.
func cleanPath(p string) (string, bool) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", true
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." || seg == "" || strings.ContainsRune(seg, 0) {
			return "", false
		}
	}
	return p, true
}

// ---- formas ----

type changeJSON struct {
	Tx        uint64     `json:"tx"`
	Parent    uint64     `json:"parent"`
	Kind      string     `json:"kind"` // import | land | revert
	Reverts   *uint64    `json:"reverts,omitempty"`
	Agent     string     `json:"agent"`
	Model     *string    `json:"model,omitempty"`
	Human     *string    `json:"human,omitempty"`
	Motive    string     `json:"motive"`
	Task      string     `json:"task,omitempty"`
	Files     int        `json:"files"`
	HasNotes  bool       `json:"has_notes"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	URL       string     `json:"url"`
	// Capa de jighub (solo en listas y detalle).
	Labels   []labelJSON      `json:"labels"`
	Comments int              `json:"comments"`
	Review   string           `json:"review"` // sin-revisar | revisado | con-reparos | reparos-resueltos
	Checks   checkSummaryJSON `json:"checks"` // estados de CI reportados sobre el cambio
}

func (a *API) changeView(base string, r store.TrunkIndex) changeJSON {
	j := changeJSON{Tx: uint64(r.Tx), Parent: uint64(r.Parent), Kind: r.Kind, Agent: r.Agent, Model: r.Model, Human: r.Human, Motive: r.Motive, Task: r.Task,
		Files: int(r.Files), HasNotes: r.HasNotes, URL: base + "/cambio/" + strconv.FormatInt(r.Tx, 10), Labels: []labelJSON{}, Review: "sin-revisar"}
	if r.OfTx != nil {
		v := uint64(*r.OfTx)
		j.Reverts = &v
	}
	if r.LandedAt.Valid {
		t := r.LandedAt.Time
		j.CreatedAt = &t
	}
	return j
}

// enrich pone etiquetas, comentarios y estado de revisión a una lista de cambios, en tres consultas para todos. see son los
// checks que cuenta: los que ve quien pide la lista.
func (a *API) enrich(ctx context.Context, cp conv.Project, list []changeJSON, see checks.Sight) {
	if len(list) == 0 {
		return
	}
	keys := make([]string, len(list))
	txs := make([]uint64, len(list))
	for i, c := range list {
		keys[i] = strconv.FormatUint(c.Tx, 10)
		txs[i] = c.Tx
	}
	if a.t.Labels != nil {
		if m, err := a.t.Labels.ForSubjects(ctx, cp, "land", keys); err == nil {
			for i, k := range keys {
				for _, l := range m[k] {
					list[i].Labels = append(list[i].Labels, labelJSON{Name: l.Name, Color: l.Color})
				}
			}
		}
	}
	if a.t.Conv != nil {
		if m, err := a.t.Conv.Counts(ctx, cp, "land", keys); err == nil {
			for i, k := range keys {
				list[i].Comments = m[k]
			}
		}
	}
	if a.checks.Checks != nil {
		if m, err := a.checks.Checks.Summaries(ctx, cp.ID, txs, see); err == nil {
			for i, tx := range txs {
				if s, ok := m[tx]; ok {
					list[i].Checks = checkSummaryJSON{Total: s.Total, Success: s.Success, Failure: s.Failure, Pending: s.Pending}
				}
			}
		}
	}
	if a.t.Reviews != nil {
		if m, err := a.t.Reviews.Summaries(ctx, cp, txs); err == nil {
			for i, tx := range txs {
				if s, ok := m[tx]; ok {
					list[i].Review = s.State()
				}
			}
		}
	}
}

// ---- tronco ----

type trunkJSON struct {
	Project    string  `json:"project"`
	Tip        uint64  `json:"tip"`
	Green      *uint64 `json:"green"`
	GreenFull  *uint64 `json:"green_full"`
	GreenScope *string `json:"green_scope"`
	Incident   bool    `json:"incident"`
	Unverified int     `json:"unverified"`
	Unfull     int     `json:"unfull"`
	Verifying  bool    `json:"verifying"`
	Agents     int     `json:"agents_working"`
	Badge      string  `json:"status"` // green | red | unverified
	URL        string  `json:"url"`
}

// StatusOf resume el estado del tronco en una palabra: green, red (incidente abierto) o unverified.
func StatusOf(f jigd.Folders) string {
	switch {
	case len(f.Trunk.Incident) > 0 && string(f.Trunk.Incident) != "null":
		return "red"
	case f.Trunk.Green != nil && *f.Trunk.Green == f.Tip:
		return "green"
	case f.Trunk.Green != nil && f.Trunk.Unverified == 0:
		return "green"
	}
	return "unverified"
}

func (a *API) trunkState(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	f, err := a.t.JD.Folders(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	ok(w, trunkJSON{Project: p.Slug, Tip: f.Tip, Green: f.Trunk.Green, GreenFull: f.Trunk.GreenFull, GreenScope: f.Trunk.GreenScope,
		Incident: len(f.Trunk.Incident) > 0 && string(f.Trunk.Incident) != "null", Unverified: f.Trunk.Unverified, Unfull: f.Trunk.Unfull, Verifying: f.Trunk.Verifying,
		Agents: f.Busy(), Badge: StatusOf(f), URL: a.base(org, p)})
}

// ---- cambios ----

func (a *API) changeList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	q := r.URL.Query()
	before := int64(1<<62 - 1)
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		before = n - 1
	}
	ctx := r.Context()
	// La primera página enseña la punta, así que el índice se pone al día antes de leerlo, como en la web: el vigía tarda (hasta
	// 30 s en un proyecto recién creado) y justo después de unir salía «No hay cambios». Si jig no contesta, sale lo indexado.
	if cursor == "" && a.t.JD != nil && p.JigdUnlinkedName == nil {
		cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
		if _, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p); err != nil {
			slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
		}
		cancel()
	}
	path, since, agent, kind, label := q.Get("path"), q.Get("since"), q.Get("agent"), q.Get("kind"), q.Get("label")
	human, until := q.Get("human"), q.Get("until")
	since, until = dayBound(since, false), dayBound(until, true)
	var txs []int64             // con `label`: los cambios que las llevan todas
	var labelled map[int64]bool // los mismos, para preguntar por uno
	if label != "" {
		keys, unknown, lerr := a.t.Labels.Filter(ctx, cp, "land", strings.Split(label, ","))
		if lerr != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
			return
		}
		if len(unknown) > 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "No existe la etiqueta «"+unknown[0]+"».")
			return
		}
		txs, labelled = make([]int64, 0, len(keys)), map[int64]bool{}
		for _, k := range keys {
			if n, e := strconv.ParseInt(k, 10, 64); e == nil {
				txs, labelled[n] = append(txs, n), true
			}
		}
	}
	// Una carpeta se resuelve con el índice de rutas y desde ahí se cruza como las etiquetas (cambios_carpeta.go).
	narrowed := label != ""
	var floor int64 // queda historia de la carpeta por debajo de este @N
	if path != "" {
		if prefix, isDir := a.folderPath(ctx, p, path); isDir {
			path = ""
			if prefix != "" {
				in, f, ok := a.folderTxs(w, ctx, p, prefix, before)
				if !ok {
					return
				}
				if floor = f; narrowed {
					in = slices.DeleteFunc(in, func(tx int64) bool { return !labelled[tx] })
				}
				txs, labelled, narrowed = in, make(map[int64]bool, len(in)), true
				for _, tx := range in {
					labelled[tx] = true
				}
			}
		}
	}
	if v := q.Get("review"); v != "" {
		state, known := review.FilterState(v)
		if !known {
			fail(w, http.StatusUnprocessableEntity, "invalid", "review admite "+strings.Join(review.FilterStates, ", ")+".")
			return
		}
		set, err := a.d.Q.TrunkTxsByReview(ctx, store.TrunkTxsByReviewParams{ProjectID: p.ID, Upto: before, Want: state, N: review.FilterWindow})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
			return
		}
		if len(set) == review.FilterWindow {
			floor = max(floor, set[len(set)-1]) // quedan más antiguos: la página siguiente sigue desde aquí
		}
		in := append([]int64{}, set...)
		if narrowed {
			in = slices.DeleteFunc(in, func(tx int64) bool { return !labelled[tx] })
		}
		txs, labelled, narrowed = in, make(map[int64]bool, len(in)), true
		for _, tx := range in {
			labelled[tx] = true
		}
	}
	// Los filtros se combinan: el que no va en la consulta se aplica aquí.
	match := func(rec store.TrunkIndex) bool {
		return (kind == "" || rec.Kind == kind) && (!narrowed || labelled[rec.Tx]) && (human == "" || rec.Human != nil && *rec.Human == human)
	}
	var rows []store.TrunkIndex
	var resume int64 // la página siguiente son los @N menores que este; 0: no hay más
	var err error
	switch {
	case kind != "" && kind != "land" && kind != "revert" && kind != "import": // no hay de esos: ni se busca
	case narrowed && len(txs) == 0:
	case path != "" || since != "" || until != "":
		lq := jigd.LogQuery{Path: path, Agent: agent, Human: human, Kind: kind, Since: since, Until: until, Before: uint64(before) + 1, Limit: limit}
		if narrowed {
			// jig no sabe de etiquetas ni de carpetas: se pide su página más grande y se cruza aquí, sin mirar por encima del último etiquetado.
			lq.Before, lq.Limit = uint64(min(before, slices.Max(txs)))+1, jigLogPage
		}
		if rows, resume, err = a.trunkByJig(ctx, p, lq, labelled); err != nil {
			a.failJD(w, err)
			return
		}
		if narrowed && resume <= slices.Min(txs) {
			resume = 0 // por debajo del primero de la lista no queda nada
		}
	default:
		fetch := func(before int64, n int32) ([]store.TrunkIndex, error) {
			return a.d.Q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: p.ID, Tx: before, Limit: n})
		}
		filtered := kind != "" || human != "" // queda algo por filtrar después de la consulta
		switch {
		case narrowed:
			fetch = func(before int64, n int32) ([]store.TrunkIndex, error) {
				return a.d.Q.ListTrunkByTxs(ctx, store.ListTrunkByTxsParams{ProjectID: p.ID, Column2: txs, Tx: before, Limit: n})
			}
			filtered = filtered || agent != ""
		case agent != "":
			fetch = func(before int64, n int32) ([]store.TrunkIndex, error) {
				return a.d.Q.ListTrunkByAgent(ctx, store.ListTrunkByAgentParams{ProjectID: p.ID, Tx: before, Agent: agent, Limit: n})
			}
		}
		batch := limit + 1
		if filtered {
			batch = 500
		}
		rows, resume, err = scanTrunk(before, batch, limit+1, func(rec store.TrunkIndex) bool {
			return match(rec) && (agent == "" || rec.Agent == agent)
		}, fetch)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	if len(rows) > limit {
		rows, resume = rows[:limit], rows[limit-1].Tx
	} else if floor > 0 && resume == 0 {
		resume = floor
	}
	pg := Page[changeJSON]{Data: []changeJSON{}}
	base := a.base(org, p)
	for _, rec := range rows {
		pg.Data = append(pg.Data, a.changeView(base, rec))
	}
	if resume > 0 {
		enc := encodeCursor(strconv.FormatInt(resume, 10))
		pg.NextCursor = &enc
		setNextLink(w, r, enc)
	}
	a.enrich(ctx, cp, pg.Data, a.checkSight(ctx, c, p))
	ok(w, pg)
}

// dayBound convierte una fecha `AAAA-MM-DD` (UTC, el día entero) en los milisegundos que jig entiende en `since` y `until`,
// que incluyen los dos extremos. Lo demás (`2h`, `@N`, milisegundos) pasa tal cual y lo juzga jig.
func dayBound(v string, end bool) string {
	d, err := time.Parse(time.DateOnly, v)
	if err != nil || d.Year() < 1970 {
		return v
	}
	ms := d.UnixMilli()
	if end {
		ms = d.AddDate(0, 0, 1).UnixMilli() - 1
	}
	return strconv.FormatInt(ms, 10)
}

// scanBatches es cuántas tandas del índice lee como mucho una petición.
const scanBatches = 40

// scanTrunk lee el índice hacia atrás desde `before`, de a `batch` filas, hasta juntar `want` que casen, llegar al principio o
// gastar scanBatches tandas. En este último caso devuelve además el último @N mirado, desde el que sigue la página siguiente.
func scanTrunk(before int64, batch, want int, match func(store.TrunkIndex) bool, fetch func(before int64, n int32) ([]store.TrunkIndex, error)) ([]store.TrunkIndex, int64, error) {
	var out []store.TrunkIndex
	for n := 1; ; n++ {
		rows, err := fetch(before, int32(batch))
		if err != nil {
			return nil, 0, err
		}
		for _, rec := range rows {
			if match(rec) {
				out = append(out, rec)
			}
		}
		if len(out) >= want || len(rows) < batch {
			return out[:min(len(out), want)], 0, nil
		}
		last := rows[len(rows)-1].Tx
		if n == scanBatches {
			return out, last, nil
		}
		before = last - 1
	}
}

// jigLogPage es lo más que devuelve una página de `log` de jig.
const jigLogPage = 1000

// trunkByJig pide a jig una sola página de `log` (examina como mucho 20.000 cambios, así que puede venir corta o vacía y seguir
// habiendo) y devuelve además el @N por debajo del cual continúa, o 0. Con `only`, deja solo esos @N.
func (a *API) trunkByJig(ctx context.Context, p store.Project, q jigd.LogQuery, only map[int64]bool) ([]store.TrunkIndex, int64, error) {
	res, err := a.t.JD.LogQuery(ctx, p.JigdProject, q)
	if err != nil {
		return nil, 0, err
	}
	var out []store.TrunkIndex
	for _, rec := range res.Records {
		if only != nil && !only[int64(rec.Tx)] {
			continue
		}
		kind := rec.IndexKind() // como en el índice: la historia traída es `import`
		if q.Kind != "" && q.Kind != kind {
			continue
		}
		row := store.TrunkIndex{Tx: int64(rec.Tx), Parent: int64(rec.Parent), Kind: kind, Agent: rec.Agent, Model: rec.Model, Human: rec.Human,
			Motive: rec.Motive, Task: rec.Task, Folder: rec.Folder, Files: int32(rec.Files), HasNotes: rec.HasNotes}
		if rec.Kind.Of != nil {
			v := int64(*rec.Kind.Of)
			row.OfTx = &v
		}
		row.LandedAt.Time, row.LandedAt.Valid = rec.Time(), rec.TimeUnixMs > 0
		out = append(out, row)
	}
	var resume int64
	if res.More && res.NextBefore != nil {
		resume = int64(*res.NextBefore)
	}
	return out, resume, nil
}

type changeDetailJSON struct {
	changeJSON
	AgentSays struct {
		Motive string `json:"motive"`
		Task   string `json:"task,omitempty"`
		Notes  string `json:"notes,omitempty"`
	} `json:"agent_says"`
	ServerSaw struct {
		Check      *jigd.Check     `json:"check,omitempty"`
		BatchSize  int             `json:"batch_size,omitempty"`
		Verified   json.RawMessage `json:"verified,omitempty"`
		RevertedBy json.RawMessage `json:"reverted_by,omitempty"`
		ApprovedBy json.RawMessage `json:"approved_by,omitempty"`
		Zones      json.RawMessage `json:"zones,omitempty"`
	} `json:"server_saw"`
	Files      []jigd.Change `json:"changed_files"` // una página; `files` dice cuántos son
	NextCursor *string       `json:"next_cursor"`   // para seguir con `changed_files`; null si no hay más
	Links      struct {
		In  []jigd.Link `json:"in"`
		Out []jigd.Link `json:"out"`
	} `json:"links"`
	Description *string `json:"description,omitempty"` // markdown de la descripción de jighub
	HiddenText  bool    `json:"hidden_text,omitempty"` // el motivo, las notas o la descripción llevan algo que la web no enseña
}

func rawOrNil(b json.RawMessage) json.RawMessage {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return b
}

// revertedNow es `reverted_by` con el estado efectivo: jig da la primera reversión aunque luego se revirtiera. Sin índice que
// leer, lo que dijo jig.
func (a *API) revertedNow(ctx context.Context, p store.Project, tx uint64, said json.RawMessage) json.RawMessage {
	reverts, err := a.d.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		return rawOrNil(said)
	}
	first, _ := strconv.ParseUint(string(said), 10, 64)
	if by := deployments.Current(reverts, tx, first); by != 0 {
		return json.RawMessage(strconv.FormatUint(by, 10))
	}
	return nil
}

func (a *API) changeGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	offset := 0 // un @N no cambia: la posición en su lista de archivos vale de una página a otra
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		offset = n
	}
	show, err := a.t.JD.Show(r.Context(), p.JigdProject, tx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := changeDetailJSON{}
	out.changeJSON = changeJSON{Tx: show.Tx, Parent: show.Parent, Kind: show.Kind.Type, Reverts: show.Kind.Of, Agent: show.Agent, Model: show.Model, Human: show.Human,
		Motive: show.Motive, Task: show.Task, Files: show.Files, HasNotes: show.HasNotes, URL: a.base(org, p) + "/cambio/" + strconv.FormatUint(tx, 10), Labels: []labelJSON{}, Review: "sin-revisar"}
	if show.TimeUnixMs > 0 {
		t := show.Time()
		out.CreatedAt = &t
	}
	out.AgentSays.Motive, out.AgentSays.Task = show.AgentSays.Motive, show.AgentSays.Task
	if n := show.AgentSays.Notes; n != nil {
		out.AgentSays.Notes = n.Text
	}
	s := show.ServerSaw
	out.ServerSaw.Check, out.ServerSaw.BatchSize = s.Check, s.BatchSize
	out.ServerSaw.Verified, out.ServerSaw.RevertedBy = rawOrNil(s.Verified), a.revertedNow(r.Context(), p, tx, s.RevertedBy)
	out.ServerSaw.Zones = rawOrNil(s.Zones)
	if a.member(r.Context(), c, p) { // quién aprobó es de los miembros
		out.ServerSaw.ApprovedBy = rawOrNil(s.ApprovedBy)
	}
	// `show` lista como mucho 1000 archivos: pasado eso hay que pedirlos todos.
	files, total := show.Changes, max(show.Files, len(show.Changes))
	if offset+limit > len(files) && total > len(files) {
		if r, good = a.heavy(w, r, listMemory); !good {
			return
		}
		if files, err = index.ChangeFiles(r.Context(), a.t.JD, p.JigdProject, tx, show); err != nil {
			a.failJD(w, err)
			return
		}
		total = len(files)
	}
	start := min(offset, len(files))
	end := min(start+limit, len(files))
	out.Files = append([]jigd.Change{}, files[start:end]...)
	if err := index.SizeChanges(r.Context(), a.t.JD, p.JigdProject, tx, show.Parent, out.Files); err != nil {
		a.failJD(w, err)
		return
	}
	if end < total && end > start {
		next := encodeCursor(strconv.Itoa(end))
		out.NextCursor = &next
		setNextLink(w, r, next)
	}
	out.Links.In, out.Links.Out = append([]jigd.Link{}, show.LinkSet.In...), append([]jigd.Link{}, show.LinkSet.Out...)
	one := []changeJSON{out.changeJSON}
	a.enrich(r.Context(), cp, one, a.checkSight(r.Context(), c, p))
	out.changeJSON = one[0]
	if d, err := a.t.Conv.Description(r.Context(), a.landSubject(cp, tx)); err == nil && d.Raw != "" {
		raw := d.Raw
		out.Description = &raw
		out.HiddenText = hiddenMarkdown(raw, d.HTML)
	}
	out.HiddenText = out.HiddenText || hiddenLines(out.Motive, out.Task) || hiddenDocument(r.Context(), out.AgentSays.Notes)
	ok(w, out)
}

type diffFileJSON struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
	Note    string `json:"note,omitempty"`
	Diff    string `json:"diff,omitempty"`
}

type diffJSON struct {
	Tx      uint64         `json:"tx,omitempty"`
	From    uint64         `json:"from,omitempty"`
	To      uint64         `json:"to,omitempty"`
	Added   int            `json:"added"`
	Removed int            `json:"removed"`
	Files   []diffFileJSON `json:"files"`
}

func diffView(d jigd.Diff, stat bool) diffJSON {
	out := diffJSON{Added: d.Added, Removed: d.Removed, Files: make([]diffFileJSON, 0, len(d.Files))}
	for _, f := range d.Files {
		j := diffFileJSON{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Binary: f.Binary, Note: f.Note}
		if !stat {
			j.Diff = f.Diff
		}
		out.Files = append(out.Files, j)
	}
	if out.Added == 0 && out.Removed == 0 {
		for _, f := range out.Files {
			out.Added += f.Added
			out.Removed += f.Removed
		}
	}
	return out
}

func (a *API) changeDiff(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	stat := r.URL.Query().Get("stat") == "true"
	path := r.URL.Query().Get("path")
	if _, okp := cleanPath(path); !okp {
		fail(w, http.StatusBadRequest, "invalid_request", "path no es una ruta válida.")
		return
	}
	weight := int64(diffMemory)
	if path != "" || stat {
		weight = listMemory
	}
	if r, good = a.heavy(w, r, weight); !good {
		return
	}
	var d jigd.Diff
	var err error
	switch {
	case path != "":
		d, err = a.t.JD.DiffTx(r.Context(), p.JigdProject, tx, path)
	case stat:
		d, err = a.t.JD.DiffStat(r.Context(), p.JigdProject, tx)
	default:
		d, err = a.t.JD.DiffAll(r.Context(), p.JigdProject, tx)
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	if path == "" && !stat && !a.more(w, diffPeak(d), weight) {
		return
	}
	out := diffView(d, stat)
	out.Tx = tx
	immutable(w, p) // un @N no cambia nunca
	okDiff(w, out)
}

func (a *API) compare(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	num := func(k string) (uint64, bool) {
		n, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Query().Get(k), "@"), 10, 64)
		return n, err == nil && n > 0
	}
	from, ok1 := num("from")
	to, ok2 := num("to")
	if !ok1 || !ok2 || from >= to {
		fail(w, http.StatusBadRequest, "invalid_request", "Pasa from y to como números de cambio, con from menor que to.")
		return
	}
	stat := r.URL.Query().Get("stat") == "true"
	weight := int64(diffMemory)
	if stat {
		weight = listMemory
	}
	if r, good = a.heavy(w, r, weight); !good {
		return
	}
	var d jigd.Diff
	var err error
	if stat {
		d, err = a.t.JD.DiffRange(r.Context(), p.JigdProject, from, to, "", true)
	} else {
		d, err = a.t.JD.DiffAll(r.Context(), p.JigdProject, jigd.RangeSpec(from, to))
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	if !stat && !a.more(w, diffPeak(d), weight) {
		return
	}
	out := diffView(d, stat)
	out.From, out.To = from, to
	immutable(w, p)
	okDiff(w, out)
}

// ---- conversación de un cambio ----

func (a *API) landSubject(cp conv.Project, tx uint64) conv.Subject {
	return conv.Subject{Project: cp, Kind: "land", Key: strconv.FormatUint(tx, 10)}
}

// landRefreshBudget es lo más que una petición espera a que el índice del tronco se ponga al día.
const landRefreshBudget = 6 * time.Second

// landExists comprueba en el índice que el @N existe; sin esto cualquiera podría crear conversaciones de cambios inventados.
func (a *API) landExists(ctx context.Context, p store.Project, tx uint64) bool {
	get := func() bool {
		_, err := a.d.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
		return err == nil
	}
	if get() {
		return true
	}
	if a.t.JD == nil {
		return false
	}
	// El índice puede ir detrás de la punta (un @N recién entrado): se pone al día una vez y se vuelve a mirar, como en la web.
	cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
	defer cancel()
	_, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p)
	return err == nil && get()
}

type reactionJSON struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
}

type anchorJSON struct {
	Tx   uint64 `json:"tx"`
	Path string `json:"path"`
	Side string `json:"side"`
	Line int    `json:"line"`
	// Start es la primera línea cuando el comentario abarca un rango que acaba en line.
	Start int `json:"start,omitempty"`
}

type landCommentJSON struct {
	ID         string         `json:"id"`
	Author     assigneeJSON   `json:"author"`
	Body       string         `json:"body"`
	HiddenText bool           `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	CreatedAt  time.Time      `json:"created_at"`
	EditedAt   *time.Time     `json:"edited_at,omitempty"`
	Reactions  []reactionJSON `json:"reactions"`
	Anchor     *anchorJSON    `json:"anchor,omitempty"`
}

type threadJSON struct {
	ID         string            `json:"id"`
	Resolved   bool              `json:"resolved"`
	ResolvedBy string            `json:"resolved_by,omitempty"`
	Comments   []landCommentJSON `json:"comments"`
	// MoreReplies son las respuestas que no van en esta página: se piden con `thread_id`.
	MoreReplies int `json:"more_replies,omitempty"`
}

func commentOf(cm conv.Comment) landCommentJSON {
	j := landCommentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.Author.Name, Kind: kindOf(cm.Author.Kind)}, Body: cm.Raw, HiddenText: hiddenMarkdown(cm.Raw, cm.HTML), CreatedAt: cm.CreatedAt, EditedAt: cm.EditedAt, Reactions: []reactionJSON{}}
	for _, rc := range cm.Reactions {
		j.Reactions = append(j.Reactions, reactionJSON{Emoji: rc.Emoji.Key, Count: rc.Count})
	}
	if cm.Anchor != nil {
		j.Anchor = &anchorJSON{Tx: cm.Anchor.Tx, Path: cm.Anchor.Path, Side: cm.Anchor.Side, Line: cm.Anchor.Line, Start: cm.Anchor.Start}
	}
	return j
}

func threadOf(t conv.Thread) threadJSON {
	j := threadJSON{ID: t.Root.ID.String(), Resolved: t.Resolved, ResolvedBy: t.ResolvedBy, Comments: []landCommentJSON{commentOf(t.Root)}, MoreReplies: t.Omitted}
	for _, rp := range t.Replies {
		if !rp.Deleted {
			j.Comments = append(j.Comments, commentOf(rp))
		}
	}
	return j
}

func (a *API) changeComments(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	a.threadPage(w, r, a.t.Conv, a.landSubject(cp, tx))
}

type commentIn struct {
	Body   string `json:"body"`
	Thread string `json:"thread_id,omitempty"`
	Path   string `json:"path,omitempty"`
	Side   string `json:"side,omitempty"`
	Line   int    `json:"line,omitempty"`
	// Start abre el comentario sobre el rango start..line, del mismo lado y seguido en el diff.
	Start int `json:"start,omitempty"`
}

func (a *API) failConv(w http.ResponseWriter, err error) {
	if failLimit(w, err) {
		return
	}
	switch {
	case errors.Is(err, conv.ErrNotYourThread):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong), errors.Is(err, conv.ErrBadThread), errors.Is(err, conv.ErrBadAnchor):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, conv.ErrNotFound), errors.Is(err, conv.ErrBadSubject):
		fail(w, http.StatusNotFound, "not_found", "No existe eso.")
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) changeComment(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	var in commentIn
	if !readJSON(w, r, &in) {
		return
	}
	ci := conv.CommentInput{Body: in.Body}
	switch {
	case in.Thread != "":
		id, err := uuid.Parse(in.Thread)
		if err != nil {
			a.failConv(w, conv.ErrBadThread)
			return
		}
		ci.ThreadID = &id
	case in.Path != "":
		if clean, okp := cleanPath(in.Path); !okp || clean != in.Path {
			a.failConv(w, conv.ErrBadAnchor)
			return
		}
		if r, good = a.heavy(w, r, listMemory); !good {
			return
		}
		d, err := a.t.JD.DiffPath(r.Context(), p.JigdProject, tx, in.Path) // solo el archivo del comentario, no el diff entero
		if err != nil && !jigd.IsNotFound(err) {
			a.failJD(w, err)
			return
		}
		var lines []conv.CtxLine
		bad := conv.ErrBadAnchor
		for _, f := range d.Files {
			if f.Path == in.Path && f.Diff != "" {
				lines, bad = conv.RangeFromDiff(f.Diff, in.Side, in.Start, in.Line, 3)
			}
		}
		if bad != nil {
			a.failConv(w, bad)
			return
		}
		ci.Anchor = &conv.Anchor{Tx: tx, Path: in.Path, Side: in.Side, Start: in.Start, Line: in.Line, Ctx: lines}
	}
	cm, err := a.t.Conv.AddComment(a.triageCtx(r, c, p), a.landSubject(cp, tx), c.convActor(), ci)
	if err != nil {
		a.failConv(w, err)
		return
	}
	root := cm.ID
	if cm.ThreadID != nil {
		root = *cm.ThreadID
	}
	// El comentario ya está guardado: sin sitio para releer el hilo no es un error, se contesta solo su id.
	sub := a.landSubject(cp, tx)
	if plan, err := a.t.Conv.PlanLatest(r.Context(), sub, root); err == nil {
		var fits bool
		if r, fits = a.talkIfRoom(w, r, plan.Bytes, plan.Rows); fits {
			if ts, err := a.t.Conv.ReadThreads(r.Context(), sub, conv.Viewer{}, plan); err == nil && len(ts) == 1 {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(threadOf(ts[0]))
				return
			}
		}
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": root.String()}) // el del hilo, como la respuesta entera
}

func (a *API) changeDescribe(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.t.Conv.SetDescription(a.triageCtx(r, c, p), a.landSubject(cp, tx), c.convActor(), in.Body); err != nil {
		a.failConv(w, err)
		return
	}
	ok(w, map[string]any{"tx": tx, "description": strings.TrimSpace(in.Body)})
}

// ---- etiquetas ----

func (a *API) labelByName(ctx context.Context, cp conv.Project, name string) (uuid.UUID, bool) {
	list, err := a.t.Labels.Effective(ctx, cp)
	if err != nil {
		return uuid.Nil, false
	}
	for _, l := range list {
		if strings.EqualFold(l.Name, name) { // PathValue ya viene sin escapar
			return l.ID, true
		}
	}
	return uuid.Nil, false
}

func (a *API) changeLabelPut(w http.ResponseWriter, r *http.Request, c caller) {
	a.changeLabel(w, r, c, true)
}

func (a *API) changeLabelDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.changeLabel(w, r, c, false)
}

func (a *API) changeLabel(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	id, found := a.labelByName(r.Context(), cp, r.PathValue("label"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe esa etiqueta en el proyecto.")
		return
	}
	var err error
	if on {
		_, err = a.t.Labels.Apply(r.Context(), a.landSubject(cp, tx), id, c.convActor())
	} else {
		_, err = a.t.Labels.Remove(r.Context(), a.landSubject(cp, tx), id, c.convActor())
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
