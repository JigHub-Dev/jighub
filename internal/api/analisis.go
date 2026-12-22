package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/obs"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Resultados de análisis de un proyecto (docs/diseno/RESULTADOS-DE-ANALISIS.md). Enviar pide `project.checks`; leer, poder
// entrar cambios; descartar, reabrir, borrar y cambiar los ajustes, mantener el proyecto. jighub no ejecuta ningún analizador.
//
//	POST   …/changes/{tx}/analysis/sarif     SARIF 2.1.0 (se admite gzip)
//	POST   …/changes/{tx}/analysis/coverage  perfil de Go, lcov, Cobertura XML o JaCoCo XML (se admite gzip)
//	GET    …/analysis/reports                informes guardados
//	DELETE …/analysis/reports/{id}           borrar un informe
//	GET    …/analysis/findings               resultados
//	GET    …/analysis/coverage               cobertura por archivo
//	POST   …/analysis/findings/{id}/dismiss  descartar con motivo
//	POST   …/analysis/findings/{id}/reopen   deshacer el descarte
//	GET    …/analysis/settings               umbrales que cuentan como check y aviso
//	PUT    …/analysis/settings               cambiarlos

// analysisMemory: leer un informe en el tope (SARIF de 32 MiB) con lo que se guarda de él mientras se escribe.
const analysisMemory = 96 << 20

func (a *API) registerAnalysis() {
	a.analysisLim = newLimiter(time.Hour)
	up := projectGroup + "/changes/{tx}/analysis"
	a.handle("POST "+up+"/sarif", a.need(a.analysisSARIF))
	a.handle("POST "+up+"/coverage", a.need(a.analysisUploadCoverage))
	b := projectGroup + "/analysis"
	a.handle("GET "+b+"/reports", a.need(a.analysisReports))
	a.handle("DELETE "+b+"/reports/{id}", a.need(a.analysisDelete))
	a.handle("GET "+b+"/findings", a.need(a.analysisFindings))
	a.handle("GET "+b+"/coverage", a.need(a.analysisCoverage))
	a.handle("POST "+b+"/findings/{id}/dismiss", a.need(a.analysisDismiss))
	a.handle("POST "+b+"/findings/{id}/reopen", a.need(a.analysisReopen))
	a.handle("GET "+b+"/settings", a.need(a.analysisSettings))
	a.handle("PUT "+b+"/settings", a.need(a.analysisSettingsPut))
}

type analysisSettingsJSON struct {
	GateSeverity string `json:"gate_severity"` // critical | high | medium | low, o vacío
	GateCoverage int    `json:"gate_coverage"` // 0 a 100; 0, sin check
	Notify       bool   `json:"notify"`
	GateAll      bool   `json:"gate_all"` // contar todo lo abierto, no solo lo nuevo
}

type analysisSettingsIn struct {
	GateSeverity string `json:"gate_severity,omitempty"`
	GateCoverage int    `json:"gate_coverage,omitempty"`
	Notify       *bool  `json:"notify,omitempty"` // sin él, con aviso
	GateAll      bool   `json:"gate_all,omitempty"`
}

func (a *API) analysisSettings(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	set, err := a.t.Analysis.Settings(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	ok(w, analysisSettingsJSON(set))
}

func (a *API) analysisSettingsPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in analysisSettingsIn
	if !readStrict(w, r, &in) {
		return
	}
	set := analysis.Settings{GateSeverity: in.GateSeverity, GateCoverage: in.GateCoverage, Notify: in.Notify == nil || *in.Notify, GateAll: in.GateAll}
	if err := a.t.Analysis.SaveSettings(r.Context(), p, set, c.actor, c.ip); err != nil {
		failAnalysis(w, err)
		return
	}
	ok(w, analysisSettingsJSON(set))
}

type analysisReportJSON struct {
	ID         string    `json:"id"`
	Tx         uint64    `json:"tx"`
	Kind       string    `json:"kind"` // sarif | coverage
	Tool       string    `json:"tool"` // la herramienta, o el formato de cobertura
	Category   string    `json:"category"`
	Current    bool      `json:"current"`
	UploadedBy string    `json:"uploaded_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	Results    int       `json:"results"` // resultados, o archivos con cobertura
	Omitted    int       `json:"omitted"`
	Unplaced   int       `json:"unplaced"`
	// Solo en la respuesta al enviar cobertura XML o JaCoCo.
	UnplacedFiles []string `json:"unplaced_files,omitempty"`
	LinesTotal    int64    `json:"lines_total"`
	LinesCovered  int64    `json:"lines_covered"`
}

type analysisUploadOut struct {
	Reports []analysisReportJSON `json:"reports"`
}

type analysisDismissalJSON struct {
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason"`
}

type analysisFindingJSON struct {
	ID        string                 `json:"id"`
	State     string                 `json:"state"` // open | dismissed
	Tx        uint64                 `json:"tx"`    // el @N del informe: las líneas son las de ese @N
	Tool      string                 `json:"tool"`
	Category  string                 `json:"category"`
	RuleID    string                 `json:"rule_id"`
	RuleName  string                 `json:"rule_name"`
	Help      string                 `json:"help"`
	HelpURL   string                 `json:"help_url"`
	Level     string                 `json:"level"`    // error | warning | note | none
	Severity  string                 `json:"severity"` // critical | high | medium | low, o vacío
	Security  bool                   `json:"security"`
	Path      string                 `json:"path"` // vacío: sin archivo
	Line      int                    `json:"line"` // 0: el archivo entero
	EndLine   int                    `json:"end_line"`
	Message   string                 `json:"message"`
	Dismissed *analysisDismissalJSON `json:"dismissed"`
}

type analysisCoverageJSON struct {
	Tx           uint64     `json:"tx"`
	Format       string     `json:"format"`
	Category     string     `json:"category"`
	Path         string     `json:"path"`
	LinesTotal   int        `json:"lines_total"`
	LinesCovered int        `json:"lines_covered"`
	Covered      [][2]int32 `json:"covered,omitempty"`   // tramos [desde, hasta]; solo al pedir un archivo
	Uncovered    [][2]int32 `json:"uncovered,omitempty"` // tramos [desde, hasta]; solo al pedir un archivo
}

type analysisDismissIn struct {
	Reason string `json:"reason"`
}

func analysisReportView(r analysis.Report) analysisReportJSON {
	return analysisReportJSON{ID: r.ID.String(), Tx: r.Tx, Kind: r.Kind, Tool: r.Tool, Category: r.Category, Current: r.Current,
		UploadedBy: r.By, CreatedAt: r.CreatedAt, Results: r.Results, Omitted: r.Omitted, Unplaced: r.Unplaced,
		UnplacedFiles: r.UnplacedFiles,
		LinesTotal:    r.LinesTotal, LinesCovered: r.LinesCovered}
}

func analysisFindingView(f analysis.Finding) analysisFindingJSON {
	out := analysisFindingJSON{ID: f.ID.String(), State: f.State(), Tx: f.Tx, Tool: f.Tool, Category: f.Category, RuleID: f.RuleID,
		RuleName: f.RuleName, Help: f.Help, HelpURL: f.HelpURL, Level: f.Level, Severity: f.Severity, Security: f.Security,
		Path: f.Path, Line: f.Line, EndLine: f.EndLine, Message: f.Message}
	if f.DismissedAt != nil {
		out.Dismissed = &analysisDismissalJSON{At: *f.DismissedAt, By: f.DismissedBy, Reason: f.Reason}
	}
	return out
}

func ranges(list []int32) [][2]int32 {
	var out [][2]int32
	for i := 0; i+1 < len(list); i += 2 {
		out = append(out, [2]int32{list[i], list[i+1]})
	}
	return out
}

// analysisProject resuelve el proyecto de la ruta y exige act. Ninguna ruta de análisis se abre a quien solo lee.
func (a *API) analysisProject(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (org store.Organization, p store.Project, good bool) {
	org, p, _, good = a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.Slug)
		return org, p, false
	}
	if a.t.Analysis == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los resultados de análisis no están disponibles en este servidor.")
		return org, p, false
	}
	return org, p, true
}

func failAnalysis(w http.ResponseWriter, err error) {
	var full *quota.Exceeded
	var format *analysis.FormatError
	switch {
	case errors.As(err, &full):
		fail(w, http.StatusPaymentRequired, "quota_exceeded", full.Error())
	case errors.As(err, &format):
		fail(w, http.StatusBadRequest, "invalid_request", format.Msg)
	case errors.Is(err, analysis.ErrTooBig):
		fail(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, analysis.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe.")
	case errors.Is(err, analysis.ErrState), errors.Is(err, analysis.ErrUnlinked):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, analysis.ErrLimit):
		fail(w, http.StatusConflict, "limit", err.Error())
	case errors.Is(err, analysis.ErrReason), errors.Is(err, analysis.ErrSettings):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, analysis.ErrCursor):
		fail(w, http.StatusBadRequest, "invalid_cursor", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// analysisBody comprueba el permiso y el ritmo, recibe el cuerpo y lo devuelve ya descomprimido. Con falso ya contestó; con
// true quien llama usa la petición devuelta y llama a done.
func (a *API) analysisBody(w http.ResponseWriter, r *http.Request, c caller) (out *http.Request, p store.Project, tx uint64, body io.Reader, done func(), good bool) {
	refuse := func(status int, code, msg string) {
		w.Header().Set("Connection", "close") // no se va a leer lo que manda
		fail(w, status, code, msg)
	}
	_, p, good = a.analysisProject(w, r, c, authz.ProjectChecks)
	if !good {
		return r, p, 0, nil, nil, false
	}
	tx, good = txParam(w, r)
	if !good {
		return r, p, 0, nil, nil, false
	}
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "identity" && encoding != "gzip" {
		refuse(http.StatusUnsupportedMediaType, "unsupported_media_type", "El cuerpo va sin comprimir o con Content-Encoding: gzip.")
		return r, p, 0, nil, nil, false
	}
	if !a.landExists(r.Context(), p, tx) {
		refuse(http.StatusNotFound, "not_found", "No existe ese cambio.")
		return r, p, 0, nil, nil, false
	}
	if limit := a.t.AnalysisPerHour; limit > 0 {
		if _, reset, allowed := a.analysisLim.take(p.ID.String(), limit); !allowed {
			wait := time.Until(reset)
			tope.SetRetryAfter(w.Header(), wait)
			obs.CountRateLimited(obs.LimiterAPI)
			refuse(http.StatusTooManyRequests, "rate_limited", "Este proyecto ya envió los informes de esta hora. Espera "+tope.Wait(wait)+".")
			return r, p, 0, nil, nil, false
		}
	}
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, analysis.MaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		var busy *tope.MemoryError
		switch {
		case errors.As(err, &busy):
			failMemory(w, err)
		case errors.As(err, &tooLarge):
			refuse(http.StatusRequestEntityTooLarge, "too_large", "El informe pasa de 16 MiB: envíalo comprimido o repártelo por categorías.")
		default:
			refuse(http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		}
		return r, p, 0, nil, nil, false
	}
	r, good = a.heavy(w, r, analysisMemory)
	if !good {
		_ = got.Close()
		return r, p, 0, nil, nil, false
	}
	// Recibir y esperar sitio puede tardar: el permiso se mira otra vez.
	if !a.can(r.Context(), c, authz.ProjectChecks, p) {
		_ = got.Close()
		a.deny(w, r, c, authz.ProjectChecks, "project", p.Slug)
		return r, p, 0, nil, nil, false
	}
	body = got
	if encoding == "gzip" {
		zr, err := gzip.NewReader(got)
		if err != nil {
			_ = got.Close()
			fail(w, http.StatusBadRequest, "invalid_request", "El cuerpo no es gzip válido.")
			return r, p, 0, nil, nil, false
		}
		body = zr
	}
	return r, p, tx, body, func() { _ = got.Close() }, true
}

func (a *API) analysisSARIF(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	r, p, tx, body, done, good := a.analysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	tools, err := analysis.ParseSARIF(body, q.Get("strip_prefix"))
	if err != nil {
		failAnalysis(w, err)
		return
	}
	saved, err := a.t.Analysis.SaveSARIF(r.Context(), p, tx, q.Get("category"), c.actor, c.ip, tools)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := analysisUploadOut{Reports: []analysisReportJSON{}}
	for _, x := range saved {
		out.Reports = append(out.Reports, analysisReportView(x))
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

// goPrefix es el módulo del go.mod de la raíz en ese @N, que el perfil de Go pone delante de cada archivo.
func (a *API) goPrefix(ctx context.Context, p store.Project, tx uint64) string {
	if a.t.JD == nil {
		return ""
	}
	b, _, err := a.t.JD.ReadFile(ctx, p.JigdProject, tx, "go.mod", 64<<10)
	if err != nil {
		return ""
	}
	if m := analysis.GoModule(b); m != "" {
		return m + "/"
	}
	return ""
}

func (a *API) analysisUploadCoverage(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	format := q.Get("format")
	if format != analysis.FormatGo && format != analysis.FormatLCOV && !analysis.XMLFormat(format) {
		w.Header().Set("Connection", "close")
		fail(w, http.StatusBadRequest, "invalid_request", "`format` es go, lcov, cobertura o jacoco.")
		return
	}
	folder, good := analysis.Folder(q.Get("source_root"))
	if !good || folder != "" && !analysis.XMLFormat(format) {
		w.Header().Set("Connection", "close")
		fail(w, http.StatusBadRequest, "invalid_request", "`source_root` es una carpeta del proyecto y solo vale con cobertura o jacoco.")
		return
	}
	r, p, tx, body, done, good := a.analysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	strip := q.Get("strip_prefix")
	if strip == "" && format == analysis.FormatGo {
		strip = a.goPrefix(r.Context(), p, tx)
	}
	var cov analysis.Coverage
	if analysis.XMLFormat(format) {
		if cov, good = a.xmlCoverage(w, r, p, tx, body, format, strip, folder); !good {
			return
		}
	} else {
		var err error
		if cov, err = analysis.ParseCoverage(body, format, strip); err != nil {
			failAnalysis(w, err)
			return
		}
	}
	saved, err := a.t.Analysis.SaveCoverage(r.Context(), p, tx, q.Get("category"), format, c.actor.ID, cov)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(analysisReportView(saved))
}

// txQuery lee `tx` de la consulta; 0 sin él.
func txQuery(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	raw := strings.TrimPrefix(r.URL.Query().Get("tx"), "@")
	if raw == "" {
		return 0, true
	}
	tx, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || tx == 0 {
		fail(w, http.StatusBadRequest, "invalid_request", "`tx` es el número de un cambio.")
		return 0, false
	}
	return tx, true
}

func (a *API) analysisReports(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	tx, good := txQuery(w, r)
	if !good {
		return
	}
	list, err := a.t.Analysis.Reports(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := []analysisReportJSON{}
	for _, x := range list {
		if tx == 0 || x.Tx == tx {
			out = append(out, analysisReportView(x))
		}
	}
	if pg, good := paginate(w, r, out, func(x analysisReportJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

// analysisSelect son los informes sobre los que se busca: los de ese @N, o los vigentes.
func (a *API) analysisSelect(w http.ResponseWriter, r *http.Request, p store.Project, kind string) ([]uuid.UUID, bool) {
	tx, good := txQuery(w, r)
	if !good {
		return nil, false
	}
	list, err := a.t.Analysis.Reports(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return nil, false
	}
	tool := r.URL.Query().Get("tool")
	return analysis.IDs(list, kind, func(x analysis.Report) bool {
		return (tx == 0 && x.Current || tx != 0 && x.Tx == tx) && (tool == "" || x.Tool == tool)
	}), true
}

func (a *API) analysisFindings(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	q := r.URL.Query()
	f := analysis.Filter{State: q.Get("state"), Level: q.Get("level"), Severity: q.Get("severity"), Security: q.Get("security") == "true"}
	if f.State == "" {
		f.State = analysis.Open
	}
	if !slices.Contains([]string{analysis.Open, analysis.Dismissed, "all"}, f.State) {
		fail(w, http.StatusBadRequest, "invalid_request", "`state` es open, dismissed o all.")
		return
	}
	if !slices.Contains([]string{"", "error", "warning", "note", "none"}, f.Level) {
		fail(w, http.StatusBadRequest, "invalid_request", "`level` es error, warning, note o none.")
		return
	}
	if !slices.Contains([]string{"", "critical", "high", "medium", "low"}, f.Severity) {
		fail(w, http.StatusBadRequest, "invalid_request", "`severity` es critical, high, medium o low.")
		return
	}
	if path := q.Get("path"); path != "" {
		f.Paths = []string{path}
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	if cursor != "" {
		id, err := uuid.Parse(cursor)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		f.After = &id
	}
	f.Limit = limit + 1
	if f.Reports, good = a.analysisSelect(w, r, p, analysis.KindSARIF); !good {
		return
	}
	list, err := a.t.Analysis.Findings(r.Context(), p.ID, f)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	pg := Page[analysisFindingJSON]{Data: []analysisFindingJSON{}}
	for _, x := range list[:min(len(list), limit)] {
		pg.Data = append(pg.Data, analysisFindingView(x))
	}
	if len(list) > limit {
		next := encodeCursor(pg.Data[len(pg.Data)-1].ID)
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}

func (a *API) analysisCoverage(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	skip := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 || n > analysis.MaxFiles*analysis.MaxReports {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		skip = n
	}
	ids, good := a.analysisSelect(w, r, p, analysis.KindCoverage)
	if !good {
		return
	}
	var paths []string
	path := r.URL.Query().Get("path")
	if path != "" {
		paths = []string{path}
	}
	list, err := a.t.Analysis.Files(r.Context(), p.ID, ids, paths, false, limit+1, skip)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	pg := Page[analysisCoverageJSON]{Data: []analysisCoverageJSON{}}
	for _, x := range list[:min(len(list), limit)] {
		out := analysisCoverageJSON{Tx: x.Tx, Format: x.Tool, Category: x.Category, Path: x.Path, LinesTotal: x.Total, LinesCovered: x.Covered}
		if path != "" {
			out.Covered, out.Uncovered = ranges(x.Hit), ranges(x.Miss)
		}
		pg.Data = append(pg.Data, out)
	}
	if len(list) > limit {
		next := encodeCursor(strconv.Itoa(skip + limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}

// analysisChange comprueba el permiso antes de leer el cuerpo (body nil: la ruta no lleva).
func (a *API) analysisChange(w http.ResponseWriter, r *http.Request, c caller, do func(store.Project, uuid.UUID) error, body any) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failAnalysis(w, analysis.ErrNotFound)
		return
	}
	if body != nil && !readStrict(w, r, body) {
		return
	}
	if err := do(p, id); err != nil {
		failAnalysis(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) analysisDismiss(w http.ResponseWriter, r *http.Request, c caller) {
	var in analysisDismissIn
	a.analysisChange(w, r, c, func(p store.Project, id uuid.UUID) error {
		return a.t.Analysis.Dismiss(r.Context(), p, id, c.actor, in.Reason, c.ip)
	}, &in)
}

func (a *API) analysisReopen(w http.ResponseWriter, r *http.Request, c caller) {
	a.analysisChange(w, r, c, func(p store.Project, id uuid.UUID) error {
		return a.t.Analysis.Reopen(r.Context(), p, id, c.actor, c.ip)
	}, nil)
}

func (a *API) analysisDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.analysisChange(w, r, c, func(p store.Project, id uuid.UUID) error {
		return a.t.Analysis.DeleteReport(r.Context(), p, id, c.actor, c.ip)
	}, nil)
}
