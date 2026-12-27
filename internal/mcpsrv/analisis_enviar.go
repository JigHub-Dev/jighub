package mcpsrv

// Enviar informes de análisis de un @N y ver los guardados (docs/diseno/RESULTADOS-DE-ANALISIS.md). Todo lo decide /api/v1.
// Lo que trae un informe lo escribió quien lo envió: va entre las marcas de texto ajeno.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// maxUploadedReport es el informe más grande que cabe como argumento; los mayores, con `jh analisis`.
const maxUploadedReport = 8 << 20

type analysisReportsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change,omitempty" jsonschema:"solo los de este @N"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type analysisUploadInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Change      uint64 `json:"change,omitempty" jsonschema:"el @N que se analizó"`
	Proposal    int    `json:"proposal,omitempty" jsonschema:"en vez de change: el número de la propuesta analizada"`
	Version     int    `json:"version,omitempty" jsonschema:"con proposal: la versión analizada"`
	Kind        string `json:"kind,omitempty" jsonschema:"sarif (por omisión), coverage o junit (resultados de pruebas)"`
	Report      string `json:"report" jsonschema:"el texto del informe, hasta 8 MiB"`
	Format      string `json:"format,omitempty" jsonschema:"solo coverage: go, lcov, cobertura, jacoco o clover"`
	Category    string `json:"category,omitempty" jsonschema:"para distinguir varios informes de la misma herramienta"`
	StripPrefix string `json:"strip_prefix,omitempty" jsonschema:"prefijo que se quita de las rutas del informe"`
	SourceRoot  string `json:"source_root,omitempty" jsonschema:"solo coverage XML: carpeta de las fuentes dentro del proyecto"`
}

type storedReport struct {
	ID            string   `json:"id"`
	Tx            uint64   `json:"tx"`
	Kind          string   `json:"kind"`
	Tool          string   `json:"tool"`
	Category      string   `json:"category"`
	Current       bool     `json:"current"`
	Results       int      `json:"results"`
	Omitted       int      `json:"omitted"`
	Unplaced      int      `json:"unplaced"`
	UnplacedFiles []string `json:"unplaced_files"`
	LinesTotal    int64    `json:"lines_total"`
	LinesCovered  int64    `json:"lines_covered"`
	URL           string   `json:"url"` // solo al enviarlo
}

// report escribe un informe guardado; va dentro de las marcas.
func (t *text) report(r storedReport) {
	what := strconv.Itoa(r.Results) + " resultados"
	if r.Kind == "coverage" {
		what = fmt.Sprintf("%d de %d líneas cubiertas en %d archivos", r.LinesCovered, r.LinesTotal, r.Results)
	}
	if r.Omitted > 0 {
		what += fmt.Sprintf(", %d fuera", r.Omitted)
	}
	if r.Unplaced > 0 {
		what += fmt.Sprintf(", %d sin ruta del proyecto", r.Unplaced)
	}
	if r.Current {
		what += ", vigente"
	}
	t.line("- %s @%d %s %s %s: %s", t.inline(r.ID, 40), r.Tx, t.inline(r.Kind, 20), t.inline(r.Tool, 80), t.inline(r.Category, 80), what)
	for _, f := range r.UnplacedFiles {
		t.line("    sin archivo que case (revisa strip_prefix y source_root): %s", t.path(f))
	}
}

func (s *session) analysisReports(ctx context.Context, in analysisReportsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Change != 0 {
		q.Set("tx", strconv.FormatUint(in.Change, 10))
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path := base + "/analysis/reports"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var pg page[storedReport]
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("No hay informes.")
		return t.finish(), nil
	}
	t.open()
	for _, r := range pg.Data {
		t.report(r)
	}
	t.close()
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) uploadAnalysis(ctx context.Context, in analysisUploadInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	target := "/changes/" + strconv.FormatUint(in.Change, 10)
	switch {
	case in.Proposal > 0 && (in.Change != 0 || in.Version < 1):
		return "", errors.New("con «proposal» va «version» (la analizada) y no «change»")
	case in.Proposal > 0:
		target = "/proposals/" + strconv.Itoa(in.Proposal)
	case in.Change == 0:
		return "", errors.New("«change» es el @N que se analizó (o «proposal» con «version»)")
	}
	if in.Report == "" {
		return "", errors.New("«report» está vacío")
	}
	if len(in.Report) > maxUploadedReport {
		return "", errors.New("el informe pasa de 8 MiB: repártelo por categorías o envíalo con `jh analisis sarif` o `jh analisis cobertura`")
	}
	q := url.Values{}
	if in.Category != "" {
		q.Set("category", in.Category)
	}
	if in.StripPrefix != "" {
		q.Set("strip_prefix", in.StripPrefix)
	}
	cual, kind := "sarif", "application/sarif+json"
	switch in.Kind {
	case "", "sarif":
	case "coverage":
		if in.Format == "" {
			return "", errors.New("la cobertura necesita «format»: go, lcov, cobertura, jacoco o clover")
		}
		cual, kind = "coverage", "text/plain; charset=utf-8"
		q.Set("format", in.Format)
		if in.SourceRoot != "" {
			q.Set("source_root", in.SourceRoot)
		}
	case "junit":
		cual = "junit"
	default:
		return "", errors.New("«kind» es sarif, coverage o junit")
	}
	if in.Proposal > 0 {
		q.Set("version", strconv.Itoa(in.Version))
	}
	path := base + target + "/analysis/" + cual
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if cual == "junit" {
		return s.uploadTests(ctx, path, in.Report)
	}
	if in.Proposal > 0 {
		var saved proposalReports
		if err := s.post(ctx, path, rawBody{kind: kind, data: []byte(in.Report)}, &saved); err != nil {
			return "", err
		}
		t := newText(ctx, textInput{})
		t.proposalReports(saved, "")
		if saved.URL != "" {
			t.line("%s", t.inline(saved.URL, 300))
		}
		t.line(s.dice("get_review (proposal=%d) dice si pasa los umbrales."), in.Proposal)
		return t.finish(), nil
	}
	// SARIF contesta una lista de informes; la cobertura, uno solo.
	var out struct {
		Reports []storedReport `json:"reports"`
		storedReport
	}
	if err := s.post(ctx, path, rawBody{kind: kind, data: []byte(in.Report)}, &out); err != nil {
		return "", err
	}
	if cual == "coverage" {
		out.Reports = []storedReport{out.storedReport}
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Informe guardado en %s:"), in.Project)
	t.open()
	for _, r := range out.Reports {
		t.report(r)
	}
	t.close()
	if len(out.Reports) > 0 && out.Reports[0].URL != "" {
		t.line("%s", t.inline(out.Reports[0].URL, 300))
	}
	t.line("%s", s.dice("analysis_results enseña los resultados abiertos."))
	return t.finish(), nil
}
