package testresults

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/analysis"
	"jighub/internal/db"
	"jighub/internal/store"
)

// Topes por proyecto (retención): al pasarlos se van los envíos más viejos.
const (
	MaxReports     = 200
	MaxStoredCases = 400_000
	MaxBytes       = 128 << 20
	MaxDays        = 90
	insertBatch    = 500
)

// Target es sobre qué se probó: un @N del principal (Tx) o una versión de propuesta (Proposal y Rev).
type Target struct {
	Tx       uint64
	Proposal uuid.UUID
	Rev      int
}

func (t Target) proposal() *uuid.UUID {
	if t.Proposal == uuid.Nil {
		return nil
	}
	return &t.Proposal
}

// Service guarda y lee los resultados.
type Service struct {
	Q    store.Querier
	Pool *pgxpool.Pool
	// Room, si no es nil, dice si al dueño de la organización le caben add bytes más.
	Room func(ctx context.Context, org uuid.UUID, add int64) error
}

// Report es un envío guardado.
type Report struct {
	ID        uuid.UUID
	Category  string
	CreatedAt time.Time
	Tests     int
	Failed    int
	Skipped   int
	Millis    int64
	Omitted   int
	By        string
}

// Result es lo último que se sabe de una prueba en un destino.
type Result struct {
	Category string
	Case
}

// Counts son las pruebas de un destino, contando cada una una vez.
type Counts struct {
	Tests, Failed, Flaky, Skipped int
	Millis                        int64
}

// Passed son las que pasaron.
func (c Counts) Passed() int { return max(c.Tests-c.Failed-c.Flaky-c.Skipped, 0) }

// Flaky es una prueba que pasó y falló sobre el mismo contenido.
type Flaky struct {
	Category, Suite, Class, Name, Path string
	Key                                string // la misma que Case.Key
	Line                               int
	Contents                           int // en cuántos @N o versiones distintas
	LastSeen                           time.Time
	LastTx                             uint64 // 0: solo en propuestas
}

// Save guarda un envío. Quien llama comprueba que el destino existe y que by puede enviar.
func (s *Service) Save(ctx context.Context, p store.Project, to Target, category string, by uuid.UUID, in Parsed) (Report, error) {
	size := in.size()
	if s.Room != nil {
		if err := s.Room(ctx, p.OrgID, size); err != nil {
			return Report{}, err
		}
	}
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockAnalysisProject(ctx, p.ID); err != nil {
		return Report{}, err
	}
	linked, err := q.LockAnalysisLinked(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && linked != p.JigdProject {
		return Report{}, analysis.ErrUnlinked
	}
	if err != nil {
		return Report{}, err
	}
	out := Report{Category: analysis.Category(category), CreatedAt: time.Now(), Tests: in.Tests, Failed: in.Failed,
		Skipped: in.Skipped, Millis: in.Millis, Omitted: in.Omitted}
	out.ID, err = q.InsertTestReport(ctx, store.InsertTestReportParams{ProjectID: p.ID, Tx: int64(to.Tx), ProposalID: to.proposal(),
		Rev: int32(to.Rev), Category: out.Category, UploadedBy: &by, Tests: int32(in.Tests), Failed: int32(in.Failed),
		Skipped: int32(in.Skipped), DurationMs: in.Millis, Stored: int32(len(in.Cases)), Omitted: int32(in.Omitted), Bytes: size})
	if errors.Is(err, pgx.ErrNoRows) {
		return Report{}, analysis.ErrUnlinked
	}
	if err != nil {
		return Report{}, err
	}
	for part := range slices.Chunk(in.Cases, insertBatch) {
		rows, err := json.Marshal(part)
		if err != nil {
			return Report{}, err
		}
		if err := q.InsertTestCases(ctx, store.InsertTestCasesParams{ReportID: out.ID, ProjectID: p.ID, Rows: rows}); err != nil {
			return Report{}, err
		}
	}
	if err := q.PruneTestReports(ctx, store.PruneTestReportsParams{ProjectID: p.ID, Keep: out.ID, MaxReports: MaxReports,
		MaxCases: MaxStoredCases, MaxBytes: MaxBytes, MaxDays: MaxDays}); err != nil {
		return Report{}, err
	}
	return out, tx.Commit(ctx)
}

// Reports son los envíos de un destino, del más nuevo al más viejo (los 50 primeros).
func (s *Service) Reports(ctx context.Context, project uuid.UUID, to Target) ([]Report, error) {
	rows, err := s.Q.ListTestReports(ctx, store.ListTestReportsParams{ProjectID: project, Tx: int64(to.Tx), ProposalID: to.proposal(), Rev: int32(to.Rev)})
	if err != nil {
		return nil, err
	}
	out := make([]Report, len(rows))
	for i, r := range rows {
		out[i] = Report{ID: r.ID, Category: r.Category, CreatedAt: r.CreatedAt.Time, Tests: int(r.Tests), Failed: int(r.Failed),
			Skipped: int(r.Skipped), Millis: r.DurationMs, Omitted: int(r.Omitted), By: r.UploadedHandle}
	}
	return out, nil
}

// Count cuenta las pruebas de un destino.
func (s *Service) Count(ctx context.Context, project uuid.UUID, to Target) (Counts, error) {
	r, err := s.Q.CountTestResults(ctx, store.CountTestResultsParams{ProjectID: project, Tx: int64(to.Tx), ProposalID: to.proposal(), Rev: int32(to.Rev)})
	if err != nil {
		return Counts{}, err
	}
	return Counts{Tests: int(r.Tests), Failed: int(r.Failed), Flaky: int(r.Flaky), Skipped: int(r.Skipped), Millis: r.DurationMs}, nil
}

// Filter elige pruebas de un destino.
type Filter struct {
	Bad     bool // solo las que fallaron, dieron error o fueron inestables
	Slowest bool // de la más lenta a la menos
	Limit   int
	Skip    int
}

// Results son las pruebas de un destino: lo que falla, primero.
func (s *Service) Results(ctx context.Context, project uuid.UUID, to Target, f Filter) ([]Result, error) {
	worst := int16(4)
	if f.Bad {
		worst = 2
	}
	rows, err := s.Q.ListTestResults(ctx, store.ListTestResultsParams{ProjectID: project, Tx: int64(to.Tx), ProposalID: to.proposal(),
		Rev: int32(to.Rev), MaxStatus: worst, Slowest: f.Slowest, Lim: int32(f.Limit), Skip: int32(f.Skip)})
	if err != nil {
		return nil, err
	}
	out := make([]Result, len(rows))
	for i, r := range rows {
		out[i] = Result{Category: r.Category, Case: Case{Key: r.Key, Suite: r.Suite, Class: r.Class, Name: r.Name, Status: r.Status,
			Millis: r.DurationMs, Path: r.Path, Line: int(r.Line), Message: r.Message, Detail: r.Detail}}
	}
	return out, nil
}

// LatestTx es el @N más alto con resultados, o 0.
func (s *Service) LatestTx(ctx context.Context, project uuid.UUID) (uint64, error) {
	n, err := s.Q.LatestTestTx(ctx, project)
	return uint64(n), err
}

// Flaky son las pruebas inestables del proyecto, las que más veces primero, entre lo que se conserva. Con keys, solo de esas.
func (s *Service) Flaky(ctx context.Context, project uuid.UUID, limit int, keys ...string) ([]Flaky, error) {
	if keys == nil { // un arreglo nil viaja como NULL
		keys = []string{}
	}
	rows, err := s.Q.ListFlakyTests(ctx, store.ListFlakyTestsParams{ProjectID: project, Keys: keys, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Flaky, len(rows))
	for i, r := range rows {
		out[i] = Flaky{Category: r.Category, Key: r.Key, Suite: r.Suite, Class: r.Class, Name: r.Name, Path: r.Path, Line: int(r.Line),
			Contents: int(r.Contents), LastSeen: r.LastSeen.Time, LastTx: uint64(r.LastTx)}
	}
	return out, nil
}
