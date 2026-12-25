package api

// Importar issues de GitHub, GitLab, Gitea o un CSV (docs/ISSUES.md, «Importar por la API»). Es lo de la pantalla
// /{org}/{proyecto}/issues/importar: project.settings y el mismo gestor (internal/issueimport), con sus topes, sus turnos y sus
// protecciones. Por aquí no se pasa token del origen: es una credencial de otro sitio y la pone una persona en la web.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// IssueSourceTools conecta el importador, que nace en la web. Se conecta con SetIssueSources.
type IssueSourceTools struct {
	// Manager es el mismo de la web: así las dos vías comparten turnos y topes.
	Manager func() *issueimport.Manager
	// Check vuelve a mirar, mientras corre, que la cuenta que importa siga pudiendo.
	Check func(account, project uuid.UUID) func(context.Context) error
	// Claim toma el turno que comparten importar y migrar; nil: no hay migraciones.
	Claim func(ctx context.Context, account uuid.UUID) (release func(), err error)
}

// SetIssueSources conecta el importador de issues.
func (a *API) SetIssueSources(t IssueSourceTools) { a.sources = t }

const issueSourcePath = "/issue-source-imports"

func (a *API) registerIssueSources() {
	b := projectGroup + issueSourcePath
	a.handle("POST "+b, a.need(a.issueSourceStart))
	a.handle("POST "+b+"/preview", a.need(a.issueSourcePreview))
	a.handle("GET "+b+"/{id}", a.need(a.issueSourceGet))
	a.handle("DELETE "+b+"/{id}", a.need(a.issueSourceCancel))
}

const (
	issueSourceBody = issueimport.CSVMaxBytes*4/3 + 256<<10 // el CSV va en base64 dentro del JSON
	issueSourceWait = 20 * time.Second
	// previewRows es cuántas filas fallidas o con avisos se devuelven; las cuentas van enteras.
	previewRows = 100
)

type issueCSVFileIn struct {
	Name    string `json:"name"`
	Content string `json:"content"` // el archivo tal cual, en base64
}

// issueCSVColumnsIn dice qué columna del CSV es cada cosa, por su encabezado. Lo que no se diga se elige solo; "" o [] es ninguna.
type issueCSVColumnsIn struct {
	Title     *string  `json:"title,omitempty"`
	Body      *string  `json:"body,omitempty"`
	Status    *string  `json:"status,omitempty"`
	Milestone *string  `json:"milestone,omitempty"`
	Date      *string  `json:"date,omitempty"`
	Author    *string  `json:"author,omitempty"`
	ID        *string  `json:"id,omitempty"`
	Type      *string  `json:"type,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Closed    []string `json:"closed,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Estimate  []string `json:"estimate,omitempty"` // puntos o talla; vale la primera con dato
	Due       []string `json:"due,omitempty"`      // fecha límite; vale la primera con dato
	// Relaciones entre filas del archivo, por su identificador: el padre, quién la bloquea y a quién bloquea.
	Parent    []string `json:"parent,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	Blocks    []string `json:"blocks,omitempty"`
	Comments  []string `json:"comments,omitempty"`
}

type issueSourceIn struct {
	Source string `json:"source"`           // github | gitlab | gitea | csv
	Repo   string `json:"repo,omitempty"`   // dueño/repo o grupo/proyecto, público
	Server string `json:"server,omitempty"` // GitLab (vacío es gitlab.com) o Gitea y Forgejo
	// OpenOnly deja fuera los cerrados del origen. Con un CSV entran todas las filas.
	OpenOnly bool               `json:"open_only,omitempty"`
	File     *issueCSVFileIn    `json:"file,omitempty"`
	Columns  *issueCSVColumnsIn `json:"columns,omitempty"`
	// Assignees empareja un asignado del CSV (como viene en el archivo) con handles de miembros, separados por comas.
	Assignees map[string]string `json:"assignees,omitempty"`
}

type issueSourceJSON struct {
	ID            string     `json:"id"`
	Source        string     `json:"source"` // github | gitlab | gitea | csv
	Repo          string     `json:"repo"`   // con un CSV, el nombre del archivo
	Server        string     `json:"server,omitempty"`
	IncludeClosed bool       `json:"include_closed"`
	By            string     `json:"by"`
	State         string     `json:"state"` // running | done | rate_limited | failed
	Queued        bool       `json:"queued"`
	Total         int        `json:"total"` // 0 si el origen no lo dijo
	Created       int        `json:"created"`
	Updated       int        `json:"updated"`
	Unchanged     int        `json:"unchanged"`
	Skipped       int        `json:"skipped"`
	Comments      int        `json:"comments"`
	Relations     int        `json:"relations"` // padre, sub-issues y bloqueos puestos
	Pictures      int        `json:"pictures"`  // imágenes del origen copiadas
	Files         int        `json:"files"`     // y adjuntos que no son imágenes
	Failed        int        `json:"failed"`
	Errors        []string   `json:"errors"`
	Omitted       []string   `json:"omitted"`
	MoreOmitted   int        `json:"more_omitted"`
	Message       string     `json:"message,omitempty"` // por qué paró
	ResetAt       *time.Time `json:"reset_at,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

func issueSourceView(r issueimport.Run) issueSourceJSON {
	j := issueSourceJSON{ID: r.ID, Source: r.Kind, Repo: r.Repo, Server: r.Server, IncludeClosed: r.IncludeClosed, By: r.By, State: r.Status,
		Queued: r.Queued, Total: r.Total, Created: r.Created, Updated: r.Updated, Unchanged: r.Unchanged, Skipped: r.Skipped, Comments: r.Comments,
		Relations: r.Relations, Pictures: r.Pictures, Files: r.Files, Failed: r.Failed, Errors: append([]string{}, r.Errors...), Omitted: append([]string{}, r.Omitted...), MoreOmitted: r.MoreOmitted,
		Message: r.Message, StartedAt: r.StartedAt}
	if !r.ResetAt.IsZero() {
		j.ResetAt = &r.ResetAt
	}
	if !r.FinishedAt.IsZero() {
		j.FinishedAt = &r.FinishedAt
	}
	return j
}

type csvRowNoteJSON struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

type csvPersonJSON struct {
	Name string `json:"name"` // como viene en el archivo
	Rows int    `json:"rows"`
	// Handle es el miembro que se llama igual; vacío: no hay y quedaría solo como texto.
	Handle string `json:"handle,omitempty"`
}

type csvTypeJSON struct {
	Name string `json:"name"`
	Rows int    `json:"rows"`
	Here string `json:"here,omitempty"` // el tipo de la organización con el que entra; vacío: sin tipo
}

type issueCSVPreviewJSON struct {
	Header []string `json:"header"` // los encabezados del archivo
	// Columns es qué encabezado quedó en cada cosa.
	Columns       map[string][]string `json:"columns"`
	Problem       string              `json:"problem,omitempty"` // por qué no se puede importar así
	Ready         int                 `json:"ready"`
	Closed        int                 `json:"closed"`
	Comments      int                 `json:"comments"`
	Relations     int                 `json:"relations"` // entre filas que entrarán
	FailedCount   int                 `json:"failed_count"`
	Failed        []csvRowNoteJSON    `json:"failed"`
	Notes         []csvRowNoteJSON    `json:"notes"`
	UnknownStates []string            `json:"unknown_states"` // entran abiertos
	DateNote      string              `json:"date_note,omitempty"`
	Assignees     []csvPersonJSON     `json:"assignees"`
	Types         []csvTypeJSON       `json:"types"`
}

// sourceProject es la puerta de estas rutas: el permiso de la pantalla de la web. Si no, ya respondió.
func (a *API) sourceProject(w http.ResponseWriter, r *http.Request, c caller) (store.Project, conv.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return p, cp, false
	}
	if a.sources.Manager == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no importa issues por la API.")
		return p, cp, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return p, cp, true
}

// importPage es la pantalla de la web donde una persona importa los issues de este proyecto, con token si hace falta.
func (a *API) importPage(r *http.Request) string {
	return strings.TrimRight(a.d.BaseURL, "/") + "/" + r.PathValue("org") + "/" + r.PathValue("project") + "/issues/importar"
}

// carriesCredential dice si la dirección de un origen trae pegada una contraseña o un token.
func carriesCredential(s string) bool {
	if strings.Contains(s, "token=") {
		return true
	}
	if _, after, ok := strings.Cut(s, "://"); ok {
		host, _, _ := strings.Cut(after, "/")
		return strings.Contains(host, "@")
	}
	user, _, ok := strings.Cut(s, "@")
	return ok && strings.Contains(user, ":")
}

// refuseCredential rechaza, sin repetirla, una dirección que trae la credencial dentro: no se usa ni queda en ningún registro.
func refuseCredential(w http.ResponseWriter, page string, addresses ...string) bool {
	if !slices.ContainsFunc(addresses, carriesCredential) {
		return false
	}
	fail(w, http.StatusBadRequest, "token_not_accepted", "La dirección del origen va sin usuario, contraseña ni token, y por aquí no se usan. "+
		"Si ese token quedó escrito en algún sitio, revócalo. Un repositorio privado lo trae una persona desde la web, en "+page+".")
	return true
}

func readIssueSource(w http.ResponseWriter, r *http.Request, page string, in *issueSourceIn) bool {
	// Un campo que no existe se rechaza: quien manda un token tiene que saber que no se usó.
	return readBody(w, r, in, bodyRules{max: issueSourceBody, strict: true,
		tooBig: "El archivo pasa de " + strconv.Itoa(issueimport.CSVMaxBytes>>20) + " MiB. Pártelo en varios: lo ya importado no se duplica.",
		unknown: map[string]bodyHint{
			"token": {"token_not_accepted", "Por aquí no se pasa token del origen: solo se importa un repositorio público. Uno privado lo importa una persona desde la web, en " + page + "."},
		}})
}

// csvByHeader cambia las columnas propuestas por las que se nombran. Un encabezado repetido vale entero en las listas.
func csvByHeader(f *issueimport.CSVFile, in *issueCSVColumnsIn) (issueimport.CSVMapping, error) {
	m := f.Propose()
	if in == nil {
		return m, nil
	}
	var missing []string
	find := func(name string) (out []int) {
		for i, h := range f.Header {
			if strings.EqualFold(strings.TrimSpace(h), strings.TrimSpace(name)) {
				out = append(out, i)
			}
		}
		if len(out) == 0 {
			missing = append(missing, issueimport.Clip(name, 60))
		}
		return out
	}
	one := func(dst *int, v *string) {
		if v == nil {
			return
		}
		*dst = -1
		if *v != "" {
			if at := find(*v); len(at) > 0 {
				*dst = at[0]
			}
		}
	}
	many := func(dst *[]int, names []string) {
		if names == nil {
			return
		}
		*dst = nil
		for _, name := range names[:min(len(names), issueimport.CSVMaxColumns)] {
			for _, i := range find(name) {
				if !slices.Contains(*dst, i) {
					*dst = append(*dst, i)
				}
			}
		}
	}
	one(&m.Title, in.Title)
	one(&m.Body, in.Body)
	one(&m.Status, in.Status)
	one(&m.Milestone, in.Milestone)
	one(&m.Date, in.Date)
	one(&m.Author, in.Author)
	one(&m.ID, in.ID)
	one(&m.Type, in.Type)
	many(&m.Labels, in.Labels)
	many(&m.Closed, in.Closed)
	many(&m.Assignees, in.Assignees)
	many(&m.Estimates, in.Estimate)
	many(&m.Dues, in.Due)
	many(&m.Comments, in.Comments)
	many(&m.Parents, in.Parent)
	many(&m.Blockers, in.BlockedBy)
	many(&m.Blocks, in.Blocks)
	if len(missing) > 0 {
		return m, errors.New("el archivo no tiene esas columnas: «" + strings.Join(missing[:min(len(missing), 10)], "», «") + "»")
	}
	return m, nil
}

func csvColumnNames(f *issueimport.CSVFile, m issueimport.CSVMapping) map[string][]string {
	out := map[string][]string{}
	put := func(k string, at ...int) {
		for _, i := range at {
			if i >= 0 && i < len(f.Header) {
				out[k] = append(out[k], f.Header[i])
			}
		}
	}
	put("title", m.Title)
	put("body", m.Body)
	put("status", m.Status)
	put("milestone", m.Milestone)
	put("date", m.Date)
	put("author", m.Author)
	put("id", m.ID)
	put("type", m.Type)
	put("labels", m.Labels...)
	put("closed", m.Closed...)
	put("assignees", m.Assignees...)
	put("estimate", m.Estimates...)
	put("due", m.Dues...)
	put("comments", m.Comments...)
	put("parent", m.Parents...)
	put("blocked_by", m.Blockers...)
	put("blocks", m.Blocks...)
	return out
}

// sourceCSV lee el archivo que va en la petición, con la memoria apartada. Quien lo recibe llama a free cuando termina con él.
func sourceCSV(w http.ResponseWriter, r *http.Request, in issueSourceIn) (file *issueimport.CSVFile, m issueimport.CSVMapping, free func(), good bool) {
	var data []byte
	if in.File != nil {
		var err error
		if data, err = base64.StdEncoding.DecodeString(in.File.Content); err != nil {
			fail(w, http.StatusBadRequest, "invalid_request", "`file.content` no es base64 válido.")
			return nil, m, nil, false
		}
	}
	if len(data) == 0 {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta el archivo: `file.name` y `file.content` (en base64).")
		return nil, m, nil, false
	}
	wait, cancel := context.WithTimeout(r.Context(), issueSourceWait)
	defer cancel()
	free, err := tope.Heavy.Lend(wait, issueimport.CSVMemory)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		fail(w, http.StatusServiceUnavailable, "busy", "El servidor está ocupado con otros trabajos grandes. Espera unos segundos y prueba otra vez.")
		return nil, m, nil, false
	}
	if file, err = issueimport.ReadCSV(issueimport.Clip(in.File.Name, 200), data); err == nil {
		m, err = csvByHeader(file, in.Columns)
	}
	if err != nil {
		free()
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return nil, m, nil, false
	}
	return file, m, free, true
}

func (a *API) issueSourcePreview(w http.ResponseWriter, r *http.Request, c caller) {
	p, cp, good := a.sourceProject(w, r, c)
	if !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in issueSourceIn
	if !readIssueSource(w, r, a.importPage(r), &in) {
		return
	}
	if in.Source != "" && in.Source != issueimport.KindCSV {
		fail(w, http.StatusBadRequest, "invalid_request", "La vista previa es de un CSV (`source`: `csv`).")
		return
	}
	file, m, free, good := sourceCSV(w, r, in)
	if !good {
		return
	}
	pv, err := file.Preview(m, a.sources.Manager().Now())
	free()
	out := issueCSVPreviewJSON{Header: file.Header, Columns: csvColumnNames(file, m), Failed: []csvRowNoteJSON{}, Notes: []csvRowNoteJSON{},
		UnknownStates: []string{}, Assignees: []csvPersonJSON{}, Types: []csvTypeJSON{}}
	if err != nil {
		out.Problem = err.Error()
		ok(w, out)
		return
	}
	out.Ready, out.Closed, out.Comments, out.DateNote = pv.Ready, pv.Closed, pv.Comments, pv.DateNote
	out.Relations = pv.Relations
	out.UnknownStates = append(out.UnknownStates, pv.UnknownStates...)
	out.FailedCount = len(pv.Failed)
	for _, f := range pv.Failed[:min(len(pv.Failed), previewRows)] {
		out.Failed = append(out.Failed, csvRowNoteJSON{Row: f.Row, Reason: f.Reason})
	}
	for _, f := range pv.Notes[:min(len(pv.Notes), previewRows)] {
		out.Notes = append(out.Notes, csvRowNoteJSON{Row: f.Row, Reason: f.Reason})
	}
	for _, x := range pv.People {
		handle, known, err := a.iss.Issues.MemberHandle(r.Context(), cp, x.Name)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los miembros.")
			return
		}
		if !known {
			handle = ""
		}
		out.Assignees = append(out.Assignees, csvPersonJSON{Name: x.Name, Rows: x.Rows, Handle: handle})
	}
	if len(pv.Types) > 0 {
		have, err := a.iss.Issues.Types(r.Context(), p.OrgID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los tipos.")
			return
		}
		for _, t := range pv.Types {
			row := csvTypeJSON{Name: t.Name, Rows: t.Rows}
			if here, match := issues.MatchType(have, t.Name); match {
				row.Here = here.Name
			}
			out.Types = append(out.Types, row)
		}
	}
	ok(w, out)
}

// csvMatched comprueba lo emparejado a mano. Un nombre mal escrito no arranca nada: lo ya importado no se vuelve a tocar.
func (a *API) csvMatched(w http.ResponseWriter, r *http.Request, cp conv.Project, pairs map[string]string) (map[string]string, bool) {
	if len(pairs) > issueimport.CSVMaxPeople {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`assignees` empareja como mucho "+strconv.Itoa(issueimport.CSVMaxPeople)+" nombres.")
		return nil, false
	}
	out := map[string]string{}
	var wrong []string
	for name, typed := range pairs {
		out[name] = issueimport.Clip(strings.TrimSpace(typed), 200)
		for _, h := range issueimport.SplitHandles(out[name]) {
			_, known, err := a.iss.Issues.MemberHandle(r.Context(), cp, h)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los miembros.")
				return nil, false
			}
			if !known && !slices.Contains(wrong, h) {
				wrong = append(wrong, h)
			}
		}
	}
	if len(wrong) > 0 {
		slices.Sort(wrong)
		fail(w, http.StatusUnprocessableEntity, "not_member",
			"No se importó nada. No son miembros que puedan leer este proyecto: «"+strings.Join(wrong[:min(len(wrong), 10)], "», «")+"».")
		return nil, false
	}
	return out, true
}

func (a *API) issueSourceStart(w http.ResponseWriter, r *http.Request, c caller) {
	p, cp, good := a.sourceProject(w, r, c)
	if !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in issueSourceIn
	if !readIssueSource(w, r, a.importPage(r), &in) {
		return
	}
	if refuseCredential(w, a.importPage(r), in.Repo, in.Server) {
		return
	}
	// Lo de un agente cuenta a quien responde por él: un turno por persona, tenga los agentes que tenga.
	turn := c.payer
	if c.payerOrg || turn == uuid.Nil {
		turn = c.actor.ID
	}
	m := a.sources.Manager()
	start := issueimport.StartInput{
		Check: a.sources.Check(c.actor.ID, p.ID), By: c.actor.Handle, ByID: c.actor.ID, ByAgent: !c.actor.IsHuman(), Turn: turn,
		From: tope.OriginKey(c.ip), IncludeClosed: !in.OpenOnly,
	}
	switch in.Source {
	case issueimport.KindCSV:
		file, mapping, free, good := sourceCSV(w, r, in)
		if !good {
			return
		}
		defer free()
		if mapping.People, good = a.csvMatched(w, r, cp, in.Assignees); !good {
			return
		}
		source, err := file.Source(mapping, m.Now)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		start.Source, start.IncludeClosed = source, true
	case issueimport.KindGitHub, issueimport.KindGitLab, issueimport.KindGitea:
		if in.File != nil || in.Columns != nil || in.Assignees != nil {
			fail(w, http.StatusBadRequest, "invalid_request", "`file`, `columns` y `assignees` son de un CSV.")
			return
		}
		start.Kind, start.Repo, start.Server = in.Source, in.Repo, in.Server
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "source", []string{issueimport.KindGitHub, issueimport.KindGitLab, issueimport.KindGitea, issueimport.KindCSV})
		return
	}
	if a.sources.Claim != nil { // con una migración viva no arranca; el turno se retiene hasta que la importación queda anotada
		release, err := a.sources.Claim(r.Context(), turn)
		if accounts.KindOf(err) != 0 {
			failConflict(w, "busy", err)
			return
		} else if err != nil {
			slog.Error("api: importar issues", "error", err)
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
			return
		}
		defer release()
	}
	run, err := m.Start(r.Context(), cp, start)
	if err != nil {
		failIssueSource(w, a.importPage(r), run, err)
		return
	}
	a.au.Log(r.Context(), audit.Event{
		OrgID: &p.OrgID, Action: "issues.import.start", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"origen": run.Kind, "servidor": run.Server, "repo": run.Repo, "con_token": false, "incluye_cerrados": run.IncludeClosed, "via": "api"},
	}.By(c.actor))
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueSourceView(run))
}

// fasterWithToken es la salida de un límite del origen: sin token el cupo es mínimo, y el token solo se pone en la web.
func fasterWithToken(page string) string {
	return ". Con un token del origen el cupo es mucho mayor: lo pone una persona en " + page + "."
}

// failIssueSource traduce por qué no arrancó.
func failIssueSource(w http.ResponseWriter, page string, run issueimport.Run, err error) {
	var rl *issueimport.RateLimitError
	switch {
	case errors.Is(err, issueimport.ErrBusy):
		failDetails(w, http.StatusConflict, "busy", err.Error(), map[string]string{"id": run.ID})
	case errors.Is(err, issueimport.ErrPerson):
		failConflict(w, "busy", err)
	case errors.Is(err, issueimport.ErrTooMany):
		failCap(w, http.StatusTooManyRequests, "too_many_imports", err.Error(),
			capDetails{Resource: "concurrent_imports", Limit: int64(issueimport.ActiveLimit()), RetryAfter: 60})
	case errors.As(err, &rl):
		if s := int(time.Until(rl.Reset).Seconds()); s > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(s))
		}
		fail(w, http.StatusTooManyRequests, "source_rate_limited", rl.Error()+fasterWithToken(page))
	case errors.Is(err, issueimport.ErrRepoName), errors.Is(err, issueimport.ErrServer), errors.Is(err, issueimport.ErrOrigin), errors.Is(err, issueimport.ErrLimit):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issueimport.ErrNotFound), errors.Is(err, issueimport.ErrAuth):
		fail(w, http.StatusUnprocessableEntity, "source_unavailable", err.Error()+". Por aquí no se pasa token: un repositorio privado lo importa una persona desde la web, en "+page+".")
	default:
		slog.Warn("api: importar issues", "error", err)
		fail(w, http.StatusBadGateway, "source_unavailable", "No pude importar. Comprueba el origen y el repositorio, y vuelve a intentarlo.")
	}
}

// sourceRun es la importación {id} del proyecto («latest»: la más reciente); si no, ya respondió.
func (a *API) sourceRun(w http.ResponseWriter, r *http.Request, p store.Project) (run issueimport.Run, found bool) {
	m := a.sources.Manager()
	if id := r.PathValue("id"); id == "latest" {
		run, found = m.Latest(p.ID)
	} else {
		run, found = m.Get(id)
	}
	if !found || run.ProjectID != p.ID {
		fail(w, http.StatusNotFound, "not_found", "No hay esa importación. Las que terminaron hace tiempo, y todas tras reiniciar el servidor, se olvidan; lo importado sigue en el proyecto.")
		return run, false
	}
	return run, true
}

func (a *API) issueSourceGet(w http.ResponseWriter, r *http.Request, c caller) {
	p, _, good := a.sourceProject(w, r, c)
	if !good {
		return
	}
	if run, found := a.sourceRun(w, r, p); found {
		j := issueSourceView(run)
		if run.Status == issueimport.RateLimited {
			j.Message = strings.TrimSuffix(j.Message, ".") + fasterWithToken(a.importPage(r))
		}
		ok(w, j)
	}
}

func (a *API) issueSourceCancel(w http.ResponseWriter, r *http.Request, c caller) {
	p, _, good := a.sourceProject(w, r, c)
	if !good {
		return
	}
	run, found := a.sourceRun(w, r, p)
	if !found {
		return
	}
	m := a.sources.Manager()
	if m.Cancel(run.ID) {
		a.au.Log(r.Context(), audit.Event{
			OrgID: &p.OrgID, Action: "issues.import.cancel", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
			Detail: map[string]any{"origen": run.Kind, "repo": run.Repo, "de": run.By},
		}.By(c.actor))
		m.Wait(run.ID, 2*time.Second)
	}
	if now, still := m.Get(run.ID); still {
		run = now
	}
	ok(w, issueSourceView(run))
}
