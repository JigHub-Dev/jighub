// Package analysis guarda lo que dicen los informes de análisis que jighub RECIBE sobre un @N: resultados SARIF 2.1.0 y
// cobertura (perfil de Go, lcov, y Cobertura, JaCoCo y Clover en XML). jighub no ejecuta ningún analizador (docs/diseno/RESULTADOS-DE-ANALISIS.md).
//
// El informe es entrada hostil: se lee en flujo y con topes (sarif.go, coverage.go), el texto queda sin caracteres de control
// ni invisibles y las rutas son relativas al proyecto (clean.go).
//
// Con umbrales del proyecto, los informes de un @N cuentan como check (gate.go), y un resultado de seguridad grave nuevo se
// avisa (alerts.go).
//
// Ninguna función decide permisos: enviar es `project.checks`; ver, `project.land`; descartar, reabrir y borrar,
// `project.settings`. Lo comprueba quien llama (internal/web, internal/api).
package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/db"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Topes de un envío.
const (
	MaxBody       = 16 << 20 // tal como viaja
	MaxRaw        = 32 << 20 // descomprimido
	MaxDepth      = 64       // anidado del JSON
	MaxString     = 4 << 20  // una cadena del JSON, tal como viene escrita
	MaxRuns       = 20
	MaxRules      = 5000 // por ejecución
	MaxResults    = 5000 // por envío, entre todas las ejecuciones
	MaxFiles      = 10_000
	MaxIntervals  = 500_000 // tramos de cobertura leídos
	MaxStored     = 200_000 // tramos de cobertura guardados
	MaxLine       = 1_000_000
	MaxPath       = 1000 // bytes: cabe en los índices
	MaxName       = 80   // herramienta y categoría
	MaxRule       = 200
	MaxMessage    = 1000
	MaxHelp       = 1000
	MaxURL        = 500
	MaxReason     = 500
	MaxUnmatched  = 20 // nombres que se devuelven de los archivos que no casaron
	insertBatch   = 500
	rowBytes      = 200 // lo que se cuenta por fila además de sus textos
	coverRowBytes = 8   // por par de líneas guardado
)

// Topes por proyecto. Al pasarlos se borran informes viejos que ya no son vigentes.
const (
	MaxReports    = 200
	MaxFindings   = 100_000
	MaxBytes      = 64 << 20
	MaxDismissals = 10_000
)

// Clases de informe y formatos de cobertura.
const (
	KindSARIF    = "sarif"
	KindCoverage = "coverage"

	FormatGo   = "go"
	FormatLCOV = "lcov"
)

// Estados de un resultado.
const (
	Open      = "open"
	Dismissed = "dismissed"
)

var (
	ErrNotFound = errors.New("no existe")                                                                                                                                                                                                                                                               // idioma: no
	ErrState    = errors.New("ya está así")                                                                                                                                                                                                                                                             // idioma: no
	ErrReason   = errors.New("escribe el motivo, de hasta 500 caracteres")                                                                                                                                                                                                                              // idioma: no
	ErrCursor   = errors.New("la lista cambió desde que empezaste a leerla: pídela desde el principio")                                                                                                                                                                                                 // idioma: no
	ErrTooBig   = errors.New(fmt.Sprintf("el informe pasa de los topes de tamaño, anidado o cantidad (por envío, como mucho %d MiB sin comprimir, %d ejecuciones, %d resultados, %d archivos y %d niveles de anidado): repártelo por categorías", MaxRaw>>20, MaxRuns, MaxResults, MaxFiles, MaxDepth)) // idioma: no
	ErrLimit    = errors.New("el proyecto llegó al tope de resultados de análisis guardados")                                                                                                                                                                                                           // idioma: no
	ErrUnlinked = errors.New("el proyecto no está enlazado con jig")                                                                                                                                                                                                                                    // idioma: no
)

// FormatError es un informe que no se entiende; el mensaje es para quien lo envió.
type FormatError struct{ Msg string }

func (e *FormatError) Error() string { return e.Msg }

func badReport(msg string) error { return &FormatError{Msg: msg} }

// Service guarda y lee los informes.
type Service struct {
	Q    store.Querier
	Pool *pgxpool.Pool
	// Room, si no es nil, dice si al dueño de la organización le caben add bytes más: un proyecto lleno no recibe informes.
	Room func(ctx context.Context, org uuid.UUID, add int64) error
	// Checks, si no es nil, recibe los checks de los umbrales del proyecto (gate.go).
	Checks *checks.Service
	// OnAlert, si no es nil, se llama tras guardar un informe con hallazgos de seguridad graves nuevos (webhooks). by es quien
	// lo envió.
	OnAlert func(ctx context.Context, p store.Project, by string, a Alert)
	// OnRegression, si no es nil, se llama cuando un informe del tronco baja la cobertura o trae errores nuevos (seguir.go).
	OnRegression func(ctx context.Context, p store.Project, by string, r Regression)
}

// Report es un informe guardado.
type Report struct {
	ID        uuid.UUID
	Tx        uint64
	Kind      string
	Tool      string // la herramienta, o el formato de cobertura
	Category  string
	CreatedAt time.Time
	Results   int // resultados, o archivos con cobertura
	Omitted   int
	Unplaced  int
	// UnplacedFiles son los primeros nombres de los que no casaron. Solo al enviar: no se guardan.
	UnplacedFiles []string
	LinesTotal    int64
	LinesCovered  int64
	Bytes         int64
	By            string // handle de quien lo envió
	Current       bool   // es el vigente de su herramienta y categoría
}

// Finding es un resultado guardado.
type Finding struct {
	ID          uuid.UUID
	ReportID    uuid.UUID
	Tx          uint64
	Tool        string
	Category    string
	RuleID      string
	RuleName    string
	Help        string
	HelpURL     string
	Level       string // error | warning | note | none
	Severity    string // critical | high | medium | low, o vacío
	Security    bool
	Path        string // vacío: sin archivo
	Line        int    // 0: el archivo entero
	EndLine     int
	Message     string
	DismissedAt *time.Time
	DismissedBy string
	Cause       string // categoría del descarte (motivos.go)
	Reason      string
}

// State es open o dismissed.
func (f Finding) State() string {
	if f.DismissedAt != nil {
		return Dismissed
	}
	return Open
}

// File es la cobertura de un archivo en un informe. Hit y Miss son pares [desde, hasta].
type File struct {
	ReportID uuid.UUID
	Tx       uint64
	Tool     string
	Category string
	Path     string
	Total    int
	Covered  int
	Hit      []int32
	Miss     []int32
}

// Filter elige resultados. Los campos vacíos no filtran.
type Filter struct {
	Reports  []uuid.UUID
	State    string // open (por defecto), dismissed o all
	Paths    []string
	Level    string
	Severity string
	Security bool
	After    *uuid.UUID
	Limit    int
}

// Category limpia la categoría que manda quien envía.
func Category(s string) string { return line(s, MaxName) }

// pending es un informe leído y todavía sin guardar.
type pending struct {
	report store.InsertAnalysisReportParams
	found  []Result
	files  []FileCover
	// Quién envía y desde dónde (solo SARIF): si el envío deja fuera resultados abiertos, queda en la auditoría.
	by *authz.Actor
	ip string
}

// SaveSARIF guarda lo leído de un SARIF: un informe por herramienta. El mismo (@N, herramienta, categoría) se sustituye.
// Quien llama comprueba que tx está en el tronco y que by puede enviar.
func (s *Service) SaveSARIF(ctx context.Context, p store.Project, tx uint64, category string, by authz.Actor, ip string, tools []Tool) ([]Report, error) {
	list := make([]pending, 0, len(tools))
	grave := false
	for _, t := range tools {
		grave = grave || slices.ContainsFunc(t.Results, graveResult)
		var size int64
		for _, f := range t.Results {
			size += f.size()
		}
		list = append(list, pending{found: t.Results, by: &by, ip: ip, report: store.InsertAnalysisReportParams{ProjectID: p.ID, Tx: int64(tx),
			Kind: KindSARIF, Tool: t.Name, Category: Category(category), UploadedBy: &by.ID, Results: int32(len(t.Results)),
			Omitted: int32(t.Omitted), Unplaced: int32(t.Unplaced), Bytes: size + rowBytes}})
	}
	var to audience
	if grave { // antes de la transacción: se pregunta por los permisos de cada uno
		to = s.audience(ctx, p)
	}
	// Quien pidió los avisos de errores nuevos (seguir.go): lo que había se lee antes de sustituirlo.
	watch := s.followers(ctx, p)
	var before map[string]map[string]bool
	if s.watching(watch) {
		var err error
		if before, err = s.errorBaseline(ctx, p.ID, tx, Category(category), tools); err != nil {
			slog.WarnContext(ctx, "análisis: no se pudo leer lo que había", "proyecto", p.Slug, "error", err)
		}
	}
	var alert Alert
	out, err := s.save(ctx, p, list, func(ctx context.Context, t pgx.Tx, added []Report) error {
		if grave {
			alert = s.alert(ctx, t, p, tx, added, to)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(before) > 0 {
		s.noticeNewErrors(ctx, p, by.ID, tx, Category(category), watch, before, tools)
	}
	if alert.Count > 0 && s.OnAlert != nil {
		s.OnAlert(ctx, p, s.handle(ctx, by.ID), alert)
	}
	s.Recheck(ctx, p, by.ID, s.txsFrom(ctx, p.ID, tx)...)
	return out, nil
}

// SaveCoverage guarda un informe de cobertura en ese formato.
func (s *Service) SaveCoverage(ctx context.Context, p store.Project, tx uint64, category, format string, by uuid.UUID, c Coverage) (Report, error) {
	var size int64
	for _, f := range c.Files {
		size += int64(len(f.Path)) + rowBytes + int64(len(f.Hit)+len(f.Miss))/2*coverRowBytes
	}
	watch := s.followers(ctx, p)
	var old Report
	compare := false
	if s.watching(watch) {
		all, err := s.Reports(ctx, p.ID)
		if err != nil {
			slog.WarnContext(ctx, "análisis: no se pudo leer lo que había", "proyecto", p.Slug, "error", err)
		}
		old, compare = previous(all, KindCoverage, format, Category(category), tx)
	}
	out, err := s.save(ctx, p, []pending{{files: c.Files, report: store.InsertAnalysisReportParams{ProjectID: p.ID, Tx: int64(tx),
		Kind: KindCoverage, Tool: format, Category: Category(category), UploadedBy: &by, Results: int32(len(c.Files)),
		Omitted: int32(c.Omitted), Unplaced: int32(c.Unmatched), LinesTotal: c.Total, LinesCovered: c.Covered, Bytes: size + rowBytes}}}, nil)
	if err != nil {
		return Report{}, err
	}
	if compare {
		s.noticeCoverage(ctx, p, by, tx, format, old, c.Covered, c.Total, watch)
	}
	s.Recheck(ctx, p, by, tx)
	out[0].UnplacedFiles = c.UnmatchedFiles
	return out[0], nil
}

// auditGone anota quién envió un informe que deja fuera resultados que estaban abiertos.
func auditGone(ctx context.Context, q *store.Queries, p store.Project, x pending) error {
	r := x.report
	before, err := q.ListAnalysisLeftBehind(ctx, store.ListAnalysisLeftBehindParams{ProjectID: p.ID, Tool: r.Tool, Category: r.Category, Tx: r.Tx})
	if err != nil {
		return err
	}
	kept := make(map[string]bool, len(x.found))
	for _, f := range x.found {
		kept[f.Fingerprint] = true
	}
	gone := 0
	for _, fingerprint := range before {
		if !kept[fingerprint] {
			gone++
		}
	}
	if gone == 0 {
		return nil
	}
	return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.AnalysisResultsGone, ResourceKind: "project", ResourceID: p.Slug, IP: x.ip,
		Detail: map[string]any{"cambio": r.Tx, "herramienta": r.Tool, "categoria": r.Category, "desaparecen": gone, "trae": len(x.found)}}.By(*x.by))
}

// save guarda los informes leídos. before, si no es nil, se llama con los guardados dentro de la misma transacción.
func (s *Service) save(ctx context.Context, p store.Project, list []pending, before func(context.Context, pgx.Tx, []Report) error) ([]Report, error) {
	if s.Room != nil {
		var add int64
		for _, x := range list {
			add += x.report.Bytes
		}
		if err := s.Room(ctx, p.OrgID, add); err != nil {
			return nil, err
		}
	}
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockAnalysisProject(ctx, p.ID); err != nil {
		return nil, err
	}
	linked, err := q.LockAnalysisLinked(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && linked != p.JigdProject {
		return nil, ErrUnlinked
	}
	if err != nil {
		return nil, err
	}
	added := map[uuid.UUID]bool{}
	for _, x := range list {
		r := x.report
		if x.by != nil { // antes de sustituir nada
			if err := auditGone(ctx, q, p, x); err != nil {
				return nil, err
			}
		}
		if _, err := q.DeleteAnalysisSlot(ctx, store.DeleteAnalysisSlotParams{ProjectID: p.ID, Tx: r.Tx, Kind: r.Kind, Tool: r.Tool, Category: r.Category}); err != nil {
			return nil, err
		}
		id, err := q.InsertAnalysisReport(ctx, r)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUnlinked
		}
		if err != nil {
			return nil, err
		}
		added[id] = true
		for part := range slices.Chunk(x.found, insertBatch) {
			rows, err := json.Marshal(part)
			if err != nil {
				return nil, err
			}
			if err := q.InsertAnalysisFindings(ctx, store.InsertAnalysisFindingsParams{ReportID: id, ProjectID: p.ID, Rows: rows}); err != nil {
				return nil, err
			}
		}
		for part := range slices.Chunk(x.files, insertBatch) {
			rows, err := json.Marshal(part)
			if err != nil {
				return nil, err
			}
			if err := q.InsertAnalysisCoverage(ctx, store.InsertAnalysisCoverageParams{ReportID: id, ProjectID: p.ID, Rows: rows}); err != nil {
				return nil, err
			}
		}
	}
	all, err := reports(ctx, q, p.ID)
	if err != nil {
		return nil, err
	}
	for _, id := range excess(all, added) {
		if _, err := q.DeleteAnalysisReport(ctx, store.DeleteAnalysisReportParams{ProjectID: p.ID, ID: id}); err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(r Report) bool { return r.ID == id })
	}
	if over(all) {
		return nil, limitError(all)
	}
	var out []Report
	for _, r := range all {
		if added[r.ID] {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Report) int { return strings.Compare(a.Tool, b.Tool) })
	if before != nil {
		if err := before(ctx, tx, out); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// totals son los resultados y los bytes que suman unos informes.
func totals(all []Report) (found int, bytes int64) {
	for _, r := range all {
		bytes += r.Bytes
		if r.Kind == KindSARIF {
			found += r.Results
		}
	}
	return found, bytes
}

// over dice si los informes de un proyecto pasan de algún tope.
func over(all []Report) bool {
	found, bytes := totals(all)
	return len(all) > MaxReports || found > MaxFindings || bytes > MaxBytes
}

// restoreLimitError es limitError para un informe que no cabe al restaurarlo.
func restoreLimitError(all []Report) error {
	found, bytes := totals(all)
	return fmt.Errorf("%w: al restaurarlo quedarían %d informes (tope %d), %d resultados (tope %d) y %d MiB (tope %d). "+ // idioma: no
		"Borra antes alguno que ya no sirva. No se restauró nada", ErrLimit, len(all), MaxReports, found, MaxFindings, (bytes+1<<20-1)>>20, MaxBytes>>20) // idioma: no
}

// limitError dice qué quedaría guardado, los topes y qué hacer: a este punto solo quedan informes vigentes y los recién
// enviados, que no se borran solos.
func limitError(all []Report) error {
	found, bytes := totals(all)
	return fmt.Errorf("%w: con este envío quedarían %d informes (tope %d), %d resultados (tope %d) y %d MiB (tope %d). "+ // idioma: no
		"Los vigentes no se borran solos: borra alguno que ya no sirva («jh analisis borrar» o DELETE …/analysis/reports/{id}) o envía menos", // idioma: no
		ErrLimit, len(all), MaxReports, found, MaxFindings, (bytes+1<<20-1)>>20, MaxBytes>>20)
}

// excess son los informes que hay que borrar para volver a los topes: los no vigentes, del más viejo al más nuevo, sin tocar
// los recién guardados. all viene del más nuevo al más viejo.
func excess(all []Report, added map[uuid.UUID]bool) []uuid.UUID {
	rest := slices.Clone(all)
	var out []uuid.UUID
	for i := len(all) - 1; i >= 0 && over(rest); i-- {
		r := all[i]
		if r.Current || added[r.ID] {
			continue
		}
		out = append(out, r.ID)
		rest = slices.DeleteFunc(rest, func(x Report) bool { return x.ID == r.ID })
	}
	return out
}

// Reports son todos los informes del proyecto, del más nuevo al más viejo, con los vigentes marcados.
func (s *Service) Reports(ctx context.Context, project uuid.UUID) ([]Report, error) {
	return reports(ctx, s.Q, project)
}

func reports(ctx context.Context, q store.Querier, project uuid.UUID) ([]Report, error) {
	rows, err := q.ListAnalysisReports(ctx, project)
	if err != nil {
		return nil, err
	}
	out := make([]Report, len(rows))
	for i, r := range rows {
		out[i] = Report{ID: r.ID, Tx: uint64(r.Tx), Kind: r.Kind, Tool: r.Tool, Category: r.Category, CreatedAt: r.CreatedAt.Time,
			Results: int(r.Results), Omitted: int(r.Omitted), Unplaced: int(r.Unplaced), LinesTotal: r.LinesTotal,
			LinesCovered: r.LinesCovered, Bytes: r.Bytes, By: r.UploadedHandle}
	}
	markCurrent(out)
	return out, nil
}

// markCurrent marca el vigente de cada (clase, herramienta, categoría): el del @N más alto y, a igualdad, el más nuevo.
func markCurrent(list []Report) {
	best := map[[3]string]int{}
	for i, r := range list {
		key := [3]string{r.Kind, r.Tool, r.Category}
		j, found := best[key]
		if !found || r.Tx > list[j].Tx || r.Tx == list[j].Tx && r.CreatedAt.After(list[j].CreatedAt) {
			best[key] = i
		}
	}
	for _, i := range best {
		list[i].Current = true
	}
}

// IDs son los de los informes de esa clase que cumplen keep.
func IDs(list []Report, kind string, keep func(Report) bool) []uuid.UUID {
	out := []uuid.UUID{}
	for _, r := range list {
		if r.Kind == kind && keep(r) {
			out = append(out, r.ID)
		}
	}
	return out
}

// IsCurrent es el filtro de IDs de los vigentes.
func IsCurrent(r Report) bool { return r.Current }

// Findings lee resultados de esos informes, lo más grave primero.
func (s *Service) Findings(ctx context.Context, project uuid.UUID, f Filter) ([]Finding, error) {
	if len(f.Reports) == 0 {
		return nil, nil
	}
	if f.State == "" {
		f.State = Open
	}
	if f.After != nil {
		if _, err := s.Q.GetAnalysisFinding(ctx, store.GetAnalysisFindingParams{ProjectID: project, ID: *f.After}); errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCursor
		} else if err != nil {
			return nil, err
		}
	}
	// Un arreglo nil viaja como NULL y el filtro «vacío es cualquiera» no dejaría pasar nada.
	paths := f.Paths
	if paths == nil {
		paths = []string{}
	}
	rows, err := s.Q.ListAnalysisFindings(ctx, store.ListAnalysisFindingsParams{ProjectID: project, ReportIds: f.Reports, Lstate: f.State,
		Paths: paths, Level: f.Level, Severity: f.Severity, OnlySecurity: f.Security, AfterID: f.After, Lim: int32(f.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Finding, len(rows))
	for i, r := range rows {
		out[i] = Finding{ID: r.ID, ReportID: r.ReportID, Tx: uint64(r.Tx), Tool: r.Tool, Category: r.Category, RuleID: r.RuleID,
			RuleName: r.RuleName, Help: r.Help, HelpURL: r.HelpUrl, Level: r.Level, Severity: r.Severity, Security: r.Security,
			Path: r.Path, Line: int(r.Line), EndLine: int(r.EndLine), Message: r.Message, DismissedBy: r.DismissedHandle, Reason: r.DismissReason, Cause: r.DismissCause}
		if r.DismissedAt.Valid {
			at := r.DismissedAt.Time
			out[i].DismissedAt = &at
			if out[i].Cause == "" {
				out[i].Cause = CauseOther
			}
		}
	}
	return out, nil
}

// Count cuenta los abiertos y los descartados de esos informes (paths vacío: en cualquier ruta).
func (s *Service) Count(ctx context.Context, project uuid.UUID, ids []uuid.UUID, paths []string) (open, dismissed int, err error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	if paths == nil {
		paths = []string{}
	}
	row, err := s.Q.CountAnalysisFindings(ctx, store.CountAnalysisFindingsParams{ProjectID: project, ReportIds: ids, Paths: paths})
	if err != nil {
		return 0, 0, err
	}
	return int(row.OpenCount), int(row.DismissedCount), nil
}

// Files es la cobertura por archivo de esos informes; worst pone delante lo que más líneas deja sin cubrir.
func (s *Service) Files(ctx context.Context, project uuid.UUID, ids []uuid.UUID, paths []string, worst bool, limit, skip int) ([]File, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if paths == nil {
		paths = []string{}
	}
	rows, err := s.Q.ListAnalysisCoverage(ctx, store.ListAnalysisCoverageParams{ProjectID: project, ReportIds: ids, Paths: paths,
		Worst: worst, Lim: int32(limit), Skip: int32(skip)})
	if err != nil {
		return nil, err
	}
	out := make([]File, len(rows))
	for i, r := range rows {
		out[i] = File{ReportID: r.ReportID, Tx: uint64(r.Tx), Tool: r.Tool, Category: r.Category, Path: r.Path,
			Total: int(r.LinesTotal), Covered: int(r.LinesCovered), Hit: r.Hit, Miss: r.Miss}
	}
	return out, nil
}

// Dismiss descarta un resultado con su categoría y su motivo: vale también para los siguientes envíos. Quien llama comprueba
// que by mantiene. Un agente no descarta lo que cuenta para el umbral de gravedad puesto: sería aflojarlo.
func (s *Service) Dismiss(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, category, reason, ip string) error {
	_, err := s.DismissMany(ctx, p, []uuid.UUID{id}, by, category, reason, ip)
	return err
}

// DismissMany descarta varios con la misma categoría y motivo, o ninguno: basta uno que no exista o que quien llama no pueda
// descartar. Da cuántos descartes nuevos quedaron; los que ya estaban descartados no cuentan.
func (s *Service) DismissMany(ctx context.Context, p store.Project, ids []uuid.UUID, by authz.Actor, category, reason, ip string) (int, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > MaxReason || strings.ContainsRune(reason, 0) {
		return 0, ErrReason
	}
	category, err := cause(category)
	if err != nil {
		return 0, err
	}
	ids = slices.Clone(ids)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) == 0 || len(ids) > MaxBatch {
		return 0, ErrBatch
	}
	done := 0
	detail := map[string]any{"motivo": reason, "clase": category}
	err = s.triaged(ctx, p, by, s.change(ctx, p, by, ip, audit.AnalysisDismissed, detail, func(q *store.Queries, detail map[string]any) error {
		have, err := q.CountAnalysisDismissals(ctx, p.ID)
		if err != nil {
			return err
		}
		var set Settings
		var thresholds []Threshold
		if by.Kind == "agent" {
			if set, err = settingsOf(ctx, q, p.ID); err != nil {
				return err
			}
			if thresholds, err = thresholdsOf(ctx, q, p.ID); err != nil {
				return err
			}
		}
		which := []string{}
		for _, id := range ids {
			f, err := finding(ctx, q, p.ID, id, detail)
			if err != nil {
				return err
			}
			if by.Kind == "agent" {
				if set.GateSeverity != "" && f.Rank <= gateRank[set.GateSeverity] {
					return &AgentError{Msg: "Este resultado cuenta para el umbral de gravedad del proyecto («" + set.GateSeverity + "»): un agente no lo descarta. Arréglalo en el código o pide a una persona que mantenga el proyecto que lo descarte. No se cambió nada."} // idioma: no
				}
				if slices.ContainsFunc(thresholds, func(t Threshold) bool {
					return (t.Blocks || t.Trunk) && t.Kind == ThresholdFindings && (t.Tool == "" || strings.EqualFold(t.Tool, f.Tool)) && f.Rank <= findingRank[t.Level]
				}) {
					return &AgentError{Msg: "Este resultado cuenta para un umbral que bloquea la unión de propuestas o que se mira en el principal: un agente no lo descarta. Arréglalo en el código o pide a una persona que mantenga el proyecto que lo descarte. No se cambió nada."} // idioma: no
				}
			}
			if int(have)+done >= MaxDismissals {
				return ErrLimit
			}
			n, err := q.DismissAnalysisFinding(ctx, store.DismissAnalysisFindingParams{ProjectID: p.ID, Tool: f.Tool, Category: f.Category,
				Fingerprint: f.Fingerprint, Reason: reason, DismissedBy: &by.ID})
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			if err := q.SetAnalysisDismissalCause(ctx, store.SetAnalysisDismissalCauseParams{ProjectID: p.ID, Tool: f.Tool,
				Category: f.Category, Fingerprint: f.Fingerprint, Cause: category}); err != nil {
				return err
			}
			done++
			which = append(which, f.Tool+" "+f.RuleID+" "+f.Path)
		}
		if done == 0 {
			return ErrState
		}
		if len(ids) > 1 {
			delete(detail, "herramienta")
			delete(detail, "regla")
			delete(detail, "ruta")
			detail["cuantos"], detail["resultados"] = done, which
		}
		return nil
	}))
	if err != nil {
		return 0, err
	}
	return done, nil
}

// Reopen deshace un descarte.
func (s *Service) Reopen(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, ip string) error {
	return s.triaged(ctx, p, by, s.change(ctx, p, by, ip, audit.AnalysisReopened, map[string]any{}, func(q *store.Queries, detail map[string]any) error {
		f, err := finding(ctx, q, p.ID, id, detail)
		if err != nil {
			return err
		}
		n, err := q.ReopenAnalysisFinding(ctx, store.ReopenAnalysisFindingParams{ProjectID: p.ID, Tool: f.Tool, Category: f.Category, Fingerprint: f.Fingerprint})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrState
		}
		return q.DeleteAnalysisDismissalCause(ctx, store.DeleteAnalysisDismissalCauseParams{ProjectID: p.ID, Tool: f.Tool,
			Category: f.Category, Fingerprint: f.Fingerprint})
	}))
}

// DeleteReport borra un informe (uno enviado por error). Sus descartes se quedan. Un agente no borra un informe de una clase
// que tiene umbral puesto: el check se calcularía sin él. Lo que sí borra queda en la papelera del proyecto.
func (s *Service) DeleteReport(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, ip string) error {
	var was []uint64 // su @N: el check que dependía de él se vuelve a mirar
	if all, err := s.Reports(ctx, p.ID); err == nil {
		for _, r := range all {
			if r.ID == id {
				was = []uint64{r.Tx}
			}
		}
	}
	return s.triaged(ctx, p, by, s.change(ctx, p, by, ip, audit.AnalysisReportDeleted, map[string]any{"informe": id.String()}, func(q *store.Queries, _ map[string]any) error {
		if by.Kind == "agent" {
			if err := keepGated(ctx, q, p.ID, id); err != nil {
				return err
			}
		}
		n, err := q.DeleteAnalysisReport(ctx, store.DeleteAnalysisReportParams{ProjectID: p.ID, ID: id})
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	}, func(ctx context.Context, tx pgx.Tx) error { return keepRemoved(ctx, tx, p, id, by) }), was...)
}

// RestoreReport devuelve un informe de la papelera, si cabe en los topes del proyecto, y vuelve a mirar su check. Quién puede
// lo comprueba quien llama.
func (s *Service) RestoreReport(ctx context.Context, p store.Project, entry uuid.UUID, by authz.Actor) error {
	if err := s.restoreWithinLimits(ctx, p, entry); err != nil {
		return err
	}
	var was []uint64
	all, _ := s.Reports(ctx, p.ID) // sin la lista, triaged mira los vigentes
	for _, r := range all {
		was = append(was, r.Tx)
	}
	return s.triaged(ctx, p, by, nil, was...)
}

// restoreWithinLimits restaura con el turno de los envíos tomado, para que la cuenta no cambie entre medias.
func (s *Service) restoreWithinLimits(ctx context.Context, p store.Project, entry uuid.UUID) error {
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockAnalysisProject(ctx, p.ID); err != nil {
		return err
	}
	var back Report
	err = tx.QueryRow(ctx, `SELECT r.kind, r.results, r.bytes FROM trash_entries t,
		jsonb_to_recordset(t.data->'rows'->'analysis_report') AS r(kind text, results int, bytes bigint)
		WHERE t.project_id = $1 AND t.id = $2 AND t.kind = $3`, p.ID, entry, string(papelera.AnalysisReport)).
		Scan(&back.Kind, &back.Results, &back.Bytes)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // Restore dice qué pasa
	case err != nil:
		return err
	default:
		all, err := reports(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if all = append(all, back); over(all) {
			return restoreLimitError(all)
		}
	}
	if _, err := papelera.Restore(ctx, s.Pool, papelera.Scope{Org: p.OrgID, Project: p.ID}, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// keepRemoved copia a la papelera el informe que borra un agente. La papelera tiene su propio tope, del mismo tamaño que el de
// los informes: borrar y volver a enviar no es una forma de ocupar sin límite.
func keepRemoved(ctx context.Context, tx pgx.Tx, p store.Project, id uuid.UUID, by authz.Actor) error {
	if by.IsHuman() {
		return nil
	}
	var size, held int64
	err := tx.QueryRow(ctx, `SELECT bytes, coalesce((SELECT sum((data->>'bytes')::bigint) FROM trash_entries WHERE project_id = $1 AND kind = $3), 0)::bigint
		FROM analysis_report WHERE project_id = $1 AND id = $2`, p.ID, id, string(papelera.AnalysisReport)).Scan(&size, &held)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if held+size > MaxBytes {
		return &AgentError{Msg: "La papelera de informes de este proyecto está llena: pide a una persona que mantenga el proyecto que elimine lo viejo (`jh quitado`). No se borró nada."} // idioma: no
	}
	return papelera.Keep(ctx, tx, by, papelera.What{Kind: papelera.AnalysisReport, ID: id, Org: p.OrgID, Project: p.ID, Bytes: size})
}

// keepGated niega a un agente borrar el informe id si su clase tiene umbral.
func keepGated(ctx context.Context, q *store.Queries, project, id uuid.UUID) error {
	set, err := settingsOf(ctx, q, project)
	if err != nil {
		return err
	}
	all, err := reports(ctx, q, project)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(r Report) bool { return r.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	thresholds, err := thresholdsOf(ctx, q, project)
	if err != nil {
		return err
	}
	switch {
	case all[i].Kind == KindSARIF && set.GateSeverity != "", all[i].Kind == KindCoverage && set.GateCoverage > 0,
		slices.ContainsFunc(thresholds, func(t Threshold) bool { return t.onTrunk(all[i]) }):
		return &AgentError{Msg: "El proyecto pide un umbral a estos informes: un agente no los borra, porque el check se calcularía sin ellos. Si el informe está mal, envía el bueno del mismo @N, herramienta y categoría (lo sustituye) o pide a una persona que mantenga el proyecto que lo borre. No se cambió nada."} // idioma: no
	}
	return nil
}

func finding(ctx context.Context, q *store.Queries, project, id uuid.UUID, detail map[string]any) (store.GetAnalysisFindingRow, error) {
	f, err := q.GetAnalysisFinding(ctx, store.GetAnalysisFindingParams{ProjectID: project, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	if err == nil {
		detail["herramienta"], detail["regla"], detail["ruta"] = f.Tool, f.RuleID, f.Path
	}
	return f, err
}

// change hace un cambio de una persona y lo deja en la auditoría, en la misma transacción. before corre antes, en ella.
func (s *Service) change(ctx context.Context, p store.Project, by authz.Actor, ip, action string, detail map[string]any,
	do func(*store.Queries, map[string]any) error, before ...func(context.Context, pgx.Tx) error) error {
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockAnalysisProject(ctx, p.ID); err != nil {
		return err
	}
	for _, f := range before {
		if err := f(ctx, tx); err != nil {
			return err
		}
	}
	if err := do(q, detail); err != nil {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.Slug, IP: ip,
		Detail: detail}.By(by)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
