package api

// Resultados de pruebas en XML JUnit (internal/testresults), por el mismo camino que los informes de análisis: enviar pide
// `project.checks`; leer, poder entrar cambios, porque la salida de un fallo puede llevar lo que las pruebas impriman.
//
//	POST …/changes/{tx}/analysis/junit                     un informe JUnit de ese @N (se admite gzip)
//	POST …/proposals/{number}/analysis/junit?version=N     de una versión de propuesta
//	GET  …/changes/{tx}/tests                              cómo salieron las pruebas; lo que falla, primero
//	GET  …/proposals/{number}/tests                        lo mismo de la versión actual (o de `version`)
//	GET  …/tests/flaky                                     pasaron y fallaron sobre el mismo contenido
//	GET  …/tests/slow                                      las más lentas del último @N con resultados

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
	"jighub/internal/testresults"
)

// Topes de una página.
const (
	maxTestsListed = 100 // inestables y lentas
)

func (a *API) registerTests() {
	a.handle("POST "+projectGroup+"/changes/{tx}/analysis/junit", a.need(a.testsUpload))
	a.handle("POST "+projectGroup+"/proposals/{number}/analysis/junit", a.need(a.propTestsUpload))
	a.handle("GET "+projectGroup+"/changes/{tx}/tests", a.need(a.changeTests))
	a.handle("GET "+projectGroup+"/proposals/{number}/tests", a.need(a.propTests))
	a.handle("GET "+projectGroup+"/tests/flaky", a.need(a.receivedFlakyTests))
	a.handle("GET "+projectGroup+"/tests/slow", a.need(a.slowTests))
}

// tests usa lo mismo que los informes de análisis: la base de datos y el cupo del dueño.
func (a *API) tests() *testresults.Service {
	return &testresults.Service{Q: a.t.Analysis.Q, Pool: a.t.Analysis.Pool, Room: a.t.Analysis.Room}
}

type testRunJSON struct {
	ID         string    `json:"id"`
	Category   string    `json:"category"`
	UploadedBy string    `json:"uploaded_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	Tests      int       `json:"tests"`
	Failed     int       `json:"failed"` // fallos y errores
	Skipped    int       `json:"skipped"`
	DurationMs int64     `json:"duration_ms"`
	Omitted    int       `json:"omitted"` // pruebas que no cupieron en el tope
	// URL es la página de lo enviado; va al enviar.
	URL string `json:"url,omitempty"`
}

type testCaseJSON struct {
	Category   string `json:"category"`
	Suite      string `json:"suite"`
	Class      string `json:"class"`
	Name       string `json:"name"`
	Status     string `json:"status"` // failed | error | flaky | skipped | passed
	DurationMs int64  `json:"duration_ms"`
	Path       string `json:"path"` // vacío: el informe no decía dónde
	Line       int    `json:"line"`
	Message    string `json:"message"`
	Detail     string `json:"detail"`
}

type testResultsJSON struct {
	Tx         uint64         `json:"tx,omitempty"`
	Version    int            `json:"version,omitempty"`
	Tests      int            `json:"tests"`
	Passed     int            `json:"passed"`
	Failed     int            `json:"failed"`
	Flaky      int            `json:"flaky"`
	Skipped    int            `json:"skipped"`
	DurationMs int64          `json:"duration_ms"`
	Reports    []testRunJSON  `json:"reports"`
	Data       []testCaseJSON `json:"data"`
	NextCursor *string        `json:"next_cursor"`
}

type testFlakyJSON struct {
	Category string    `json:"category"`
	Suite    string    `json:"suite"`
	Class    string    `json:"class"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Line     int       `json:"line"`
	Contents int       `json:"contents"` // en cuántos @N o versiones distintas pasó y falló
	LastSeen time.Time `json:"last_seen"`
	LastTx   uint64    `json:"last_tx,omitempty"`
}

type testFlakyListJSON struct {
	Data []testFlakyJSON `json:"data"`
}

type testSlowListJSON struct {
	Tx   uint64         `json:"tx"` // 0: el proyecto no tiene resultados de ningún @N
	Data []testCaseJSON `json:"data"`
}

func testRunView(r testresults.Report) testRunJSON {
	return testRunJSON{ID: r.ID.String(), Category: r.Category, UploadedBy: r.By, CreatedAt: r.CreatedAt, Tests: r.Tests,
		Failed: r.Failed, Skipped: r.Skipped, DurationMs: r.Millis, Omitted: r.Omitted}
}

func testCaseView(x testresults.Result) testCaseJSON {
	return testCaseJSON{Category: x.Category, Suite: x.Suite, Class: x.Class, Name: x.Name, Status: testresults.StatusName(x.Status),
		DurationMs: x.Millis, Path: x.Path, Line: x.Line, Message: x.Message, Detail: x.Detail}
}

func failTests(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, testresults.ErrTooBig):
		failTooBig(w, err.Error(), "test_report", testresults.MaxRaw)
	case errors.Is(err, testresults.ErrFormat):
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		failAnalysis(w, err)
	}
}

// readTests lee el cuerpo ya recibido y lo guarda sobre to.
func (a *API) readTests(w http.ResponseWriter, r *http.Request, c caller, p store.Project, to testresults.Target, body io.Reader, page string) {
	q := r.URL.Query()
	parsed, err := testresults.Parse(body, q.Get("strip_prefix"))
	if err != nil {
		failTests(w, err)
		return
	}
	saved, err := a.tests().Save(r.Context(), p, to, q.Get("category"), c.actor.ID, parsed)
	if err != nil {
		failTests(w, err)
		return
	}
	out := testRunView(saved)
	out.URL = page
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) testsUpload(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, tx, body, done, good := a.analysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	page := a.projectBase(r.PathValue("org"), p.Slug) + "/cambio/" + strconv.FormatUint(tx, 10)
	a.readTests(w, r, c, p, testresults.Target{Tx: tx}, body, page)
}

func (a *API) propTestsUpload(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, to, body, done, good := a.propAnalysisBody(w, r, c)
	if !good {
		return
	}
	defer done()
	page := a.projectBase(r.PathValue("org"), p.Slug) + "/propuestas/" + strconv.Itoa(pr.Number)
	a.readTests(w, r, c, p, testresults.Target{Proposal: to.ID, Rev: to.Rev}, body, page)
}

// writeTests contesta cómo salieron las pruebas de to. `all=true` incluye las que pasaron y las saltadas.
func (a *API) writeTests(w http.ResponseWriter, r *http.Request, p store.Project, to testresults.Target) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	skip := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 || n > testresults.MaxStoredCases {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		skip = n
	}
	s := a.tests()
	counts, err := s.Count(r.Context(), p.ID, to)
	if err != nil {
		failTests(w, err)
		return
	}
	reports, err := s.Reports(r.Context(), p.ID, to)
	if err != nil {
		failTests(w, err)
		return
	}
	list, err := s.Results(r.Context(), p.ID, to, testresults.Filter{Bad: r.URL.Query().Get("all") != "true", Limit: limit + 1, Skip: skip})
	if err != nil {
		failTests(w, err)
		return
	}
	out := testResultsJSON{Tx: to.Tx, Version: to.Rev, Tests: counts.Tests, Passed: counts.Passed(), Failed: counts.Failed,
		Flaky: counts.Flaky, Skipped: counts.Skipped, DurationMs: counts.Millis, Reports: []testRunJSON{}, Data: []testCaseJSON{}}
	for _, x := range reports {
		out.Reports = append(out.Reports, testRunView(x))
	}
	for _, x := range list[:min(len(list), limit)] {
		out.Data = append(out.Data, testCaseView(x))
	}
	if len(list) > limit {
		next := encodeCursor(strconv.Itoa(skip + limit))
		out.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, out)
}

func (a *API) changeTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	a.writeTests(w, r, p, testresults.Target{Tx: tx})
}

func (a *API) propTests(w http.ResponseWriter, r *http.Request, c caller) {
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
		if err != nil || n < 1 || n > pr.Rev {
			failDetails(w, http.StatusBadRequest, "invalid_request", "`version` es el número de una versión de la propuesta.", versionRequired)
			return
		}
		rev = n
	}
	a.writeTests(w, r, p, testresults.Target{Proposal: pr.ID, Rev: rev})
}

// testsLimit lee `limit` de las listas cortas: 1 a 100.
func testsLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 50, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxTestsListed {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`limit` va de 1 a 100.",
			campoerr.Dato{Field: "limit", Expected: "de 1 a 100", Min: 1, Max: maxTestsListed})
		return 0, false
	}
	return n, true
}

func (a *API) receivedFlakyTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	limit, good := testsLimit(w, r)
	if !good {
		return
	}
	list, err := a.tests().Flaky(r.Context(), p.ID, limit)
	if err != nil {
		failTests(w, err)
		return
	}
	out := testFlakyListJSON{Data: []testFlakyJSON{}}
	for _, x := range list {
		out.Data = append(out.Data, testFlakyJSON{Category: x.Category, Suite: x.Suite, Class: x.Class, Name: x.Name, Path: x.Path,
			Line: x.Line, Contents: x.Contents, LastSeen: x.LastSeen, LastTx: x.LastTx})
	}
	ok(w, out)
}

func (a *API) slowTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	limit, good := testsLimit(w, r)
	if !good {
		return
	}
	s := a.tests()
	tx, err := s.LatestTx(r.Context(), p.ID)
	if err != nil {
		failTests(w, err)
		return
	}
	out := testSlowListJSON{Tx: tx, Data: []testCaseJSON{}}
	if tx > 0 {
		list, err := s.Results(r.Context(), p.ID, testresults.Target{Tx: tx}, testresults.Filter{Slowest: true, Limit: limit})
		if err != nil {
			failTests(w, err)
			return
		}
		for _, x := range list {
			out.Data = append(out.Data, testCaseView(x))
		}
	}
	ok(w, out)
}
