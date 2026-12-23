package api

// Resultados de análisis de una versión de propuesta. Los permisos son los de un @N: enviar pide `project.checks`; leer,
// poder entrar cambios.
//
//	POST …/proposals/{number}/analysis/sarif?version=N     SARIF 2.1.0 (se admite gzip)
//	POST …/proposals/{number}/analysis/coverage?version=N  perfil de Go, lcov, Cobertura XML o JaCoCo XML (se admite gzip)
//	GET  …/proposals/{number}/analysis                     lo guardado de la versión actual (o de `version`)

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/difftext"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func (a *API) registerProposalAnalysis() {
	b := projectGroup + "/proposals/{number}/analysis"
	a.handle("GET "+b, a.need(a.propAnalysis))
	a.handle("POST "+b+"/sarif", a.need(a.propAnalysisSARIF))
	a.handle("POST "+b+"/coverage", a.need(a.propAnalysisCoverage))
}

type proposalFindingJSON struct {
	RuleID   string `json:"rule_id"`
	RuleName string `json:"rule_name"`
	Level    string `json:"level"`
	Severity string `json:"severity"`
	Security bool   `json:"security"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	EndLine  int    `json:"end_line"`
	Message  string `json:"message"`
	Help     string `json:"help"`
	HelpURL  string `json:"help_url"`
	// New dice que no está en el tronco. Solo al consultar (GET).
	New *bool `json:"new,omitempty"`
}

type proposalCoverFileJSON struct {
	Path         string     `json:"path"`
	LinesTotal   int        `json:"lines_total"`
	LinesCovered int        `json:"lines_covered"`
	Uncovered    [][2]int32 `json:"uncovered"`
}

type proposalReportJSON struct {
	Kind         string                  `json:"kind"` // sarif | coverage
	Tool         string                  `json:"tool"`
	Category     string                  `json:"category"`
	UploadedBy   string                  `json:"uploaded_by,omitempty"`
	CreatedAt    *time.Time              `json:"created_at,omitempty"`
	Results      int                     `json:"results"`
	Omitted      int                     `json:"omitted"`
	LinesTotal   int64                   `json:"lines_total"`
	LinesCovered int64                   `json:"lines_covered"`
	Findings     []proposalFindingJSON   `json:"findings"`
	Files        []proposalCoverFileJSON `json:"files"`
}

type proposalAnalysisJSON struct {
	Version int                  `json:"version"`
	Reports []proposalReportJSON `json:"reports"`
	// EarlierVersion, cuando la versión pedida no tiene informes: la anterior que sí los tiene (se piden con `version`).
	EarlierVersion int `json:"earlier_version,omitempty"`
	// URL es la página de estos informes; va al enviarlos.
	URL string `json:"url,omitempty"`
}

func proposalReportView(r analysis.ProposalReport) proposalReportJSON {
	out := proposalReportJSON{Kind: r.Kind, Tool: r.Tool, Category: r.Category, UploadedBy: r.By, Results: r.Results, Omitted: r.Omitted,
		LinesTotal: r.LinesTotal, LinesCovered: r.LinesCovered, Findings: []proposalFindingJSON{}, Files: []proposalCoverFileJSON{}}
	if !r.CreatedAt.IsZero() {
		out.CreatedAt = &r.CreatedAt
	}
	for _, f := range r.Findings {
		out.Findings = append(out.Findings, proposalFindingJSON{RuleID: f.RuleID, RuleName: f.RuleName, Level: f.Level, Severity: f.Severity,
			Security: f.Security, Path: f.Path, Line: int(f.Line), EndLine: int(f.EndLine), Message: f.Message, Help: f.Help, HelpURL: f.HelpURL})
	}
	for _, f := range r.Files {
		out.Files = append(out.Files, proposalCoverFileJSON{Path: f.Path, LinesTotal: f.Total, LinesCovered: f.Covered, Uncovered: ranges(f.Miss)})
	}
	return out
}

// addedLines son, por archivo, los tramos de líneas que la versión añade.
func addedLines(changes []proposals.Change) map[string][]int32 {
	out := map[string][]int32{}
	for _, c := range changes {
		if c.Op == "delete" || c.Binary {
			continue
		}
		ranges := difftext.Added(c.Diff)
		if c.Diff == "" && c.BaseHash != c.NewHash { // sin diff guardado: se mide el archivo entero, no se da por cubierto
			ranges = []int32{1, analysis.MaxLine}
		}
		if len(ranges) > 0 {
			out[c.Path] = ranges
		}
	}
	return out
}

// analysisProposal resuelve la propuesta de la ruta en p; con falso ya contestó.
func (a *API) analysisProposal(w http.ResponseWriter, r *http.Request, p store.Project) (proposals.Proposal, bool) {
	var none proposals.Proposal
	if a.prop.Props == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las propuestas no están disponibles en este servidor.")
		return none, false
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return none, false
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return none, false
	}
	return pr, true
}

func (a *API) propAnalysis(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	pr, good := a.analysisProposal(w, r, p)
	if !good {
		return
	}
	rev := pr.Rev
	if raw := r.URL.Query().Get("version"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			failDetails(w, http.StatusBadRequest, "invalid_request", "`version` es el número de una versión de la propuesta.", versionRequired)
			return
		}
		rev = n
	}
	list, err := a.t.Analysis.ProposalReports(r.Context(), p.ID, pr.ID, rev)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := proposalAnalysisJSON{Version: rev, Reports: []proposalReportJSON{}}
	isNew, err := a.t.Analysis.NewInProposal(r.Context(), p.ID, list)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	for _, x := range list {
		view := proposalReportView(x)
		for i := range view.Findings { // en el mismo orden que los del informe
			fresh := isNew(x, x.Findings[i])
			view.Findings[i].New = &fresh
		}
		out.Reports = append(out.Reports, view)
	}
	if len(list) == 0 {
		if out.EarlierVersion, err = a.t.Analysis.ProposalEarlierRev(r.Context(), p.ID, pr.ID, rev); err != nil {
			failAnalysis(w, err)
			return
		}
	}
	ok(w, out)
}

// propAnalysisBody comprueba permiso, propuesta, versión y ritmo, y recibe el cuerpo. Con true quien llama usa la petición
// devuelta (lee jig del tronco de la propuesta) y llama a done.
func (a *API) propAnalysisBody(w http.ResponseWriter, r *http.Request, c caller) (out *http.Request, p store.Project, pr proposals.Proposal, to analysis.ProposalTarget, body io.Reader, done func(), good bool) {
	refuse := func(status int, code, msg string) {
		w.Header().Set("Connection", "close") // no se va a leer lo que manda
		fail(w, status, code, msg)
	}
	_, p, good = a.analysisProject(w, r, c, authz.ProjectChecks)
	if !good {
		return r, p, pr, to, nil, nil, false
	}
	pr, good = a.analysisProposal(w, r, p)
	if !good {
		return r, p, pr, to, nil, nil, false
	}
	if pr.State != proposals.StateOpen {
		refuse(http.StatusConflict, "conflict", "La propuesta ya no está abierta: envía los informes sobre el @N en el que entró.")
		return r, p, pr, to, nil, nil, false
	}
	if r.URL.Query().Get("version") != strconv.Itoa(pr.Rev) {
		refuse(http.StatusConflict, "conflict", "`version` es la versión que analizaste; la propuesta va por la "+strconv.Itoa(pr.Rev)+": analiza esa y envíala con su número.")
		return r, p, pr, to, nil, nil, false
	}
	files, err := a.prop.Props.Files(r.Context(), pr, pr.Rev)
	if err != nil {
		w.Header().Set("Connection", "close")
		a.failProp(w, err)
		return r, p, pr, to, nil, nil, false
	}
	to = analysis.ProposalTarget{ID: pr.ID, Rev: pr.Rev, Touched: map[string]bool{}}
	for _, f := range files {
		if f.Op != "delete" && !f.Binary {
			to.Touched[f.Path] = true
		}
	}
	r = r.WithContext(jigd.WithTrunk(r.Context(), pr.Trunk))
	r, body, done, good = a.analysisReceive(w, r, c, p)
	return r, p, pr, to, body, done, good
}

func (a *API) propAnalysisSARIF(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	r, p, _, to, body, done, good := a.propAnalysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	tools, err := analysis.ParseSARIF(body, q.Get("strip_prefix"))
	if err != nil {
		failAnalysis(w, err)
		return
	}
	saved, err := a.t.Analysis.SaveProposalSARIF(r.Context(), p, to, q.Get("category"), c.actor.ID, tools)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := proposalAnalysisJSON{Version: to.Rev, Reports: []proposalReportJSON{}}
	for _, x := range saved {
		out.Reports = append(out.Reports, proposalReportView(x))
	}
	out.URL = a.proposalAnalysisURL(r, p, to.Rev)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

// proposalAnalysisURL es la página de los informes de una versión de la propuesta de la petición.
func (a *API) proposalAnalysisURL(r *http.Request, p store.Project, version int) string {
	return a.projectBase(r.PathValue("org"), p.Slug) + "/propuestas/" + r.PathValue("number") + "/analisis/" + strconv.Itoa(version)
}

func (a *API) propAnalysisCoverage(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	format, folder, good := coverageQuery(w, r)
	if !good {
		return
	}
	r, p, pr, to, body, done, good := a.propAnalysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	strip := q.Get("strip_prefix")
	if strip == "" && format == analysis.FormatGo {
		strip = a.goPrefix(r.Context(), p, pr.BaseTx)
	}
	var cov analysis.Coverage
	if analysis.XMLFormat(format) {
		// Las rutas se casan con el árbol de la base y con los archivos de la versión, que pueden ser nuevos.
		added := make([]string, 0, len(to.Touched))
		for path := range to.Touched {
			added = append(added, path)
		}
		if cov, good = a.xmlCoverage(w, r, p, pr.BaseTx, body, format, strip, folder, added...); !good {
			return
		}
	} else {
		var err error
		if cov, err = analysis.ParseCoverage(body, format, strip); err != nil {
			failAnalysis(w, err)
			return
		}
	}
	// Las líneas que la versión añade, para «cobertura de lo cambiado» (analysis/umbrales.go).
	changes, err := a.prop.Props.Changes(r.Context(), pr, pr.Rev)
	if err != nil {
		a.failProp(w, err)
		return
	}
	to.Added = addedLines(changes)
	saved, err := a.t.Analysis.SaveProposalCoverage(r.Context(), p, to, q.Get("category"), format, c.actor.ID, cov)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(proposalAnalysisJSON{Version: to.Rev, Reports: []proposalReportJSON{proposalReportView(saved)},
		URL: a.proposalAnalysisURL(r, p, to.Rev)})
}
