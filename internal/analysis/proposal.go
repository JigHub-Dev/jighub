package analysis

// Informes sobre una versión de propuesta. Lo propuesto no está en ningún @N: quien lo analiza dice la versión, y solo se
// guarda lo de los archivos que esa versión toca. No cuentan como check, no avisan y no salen en la página de análisis del
// proyecto: se ven en los archivos de la propuesta y en sus rutas. Lo descartado por huella en el proyecto tampoco se ve aquí.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/store"
)

// Topes de una propuesta.
const (
	MaxProposalReports  = 10       // (clase, herramienta, categoría) por versión
	MaxProposalFindings = 500      // por informe, los más graves
	MaxProposalData     = 1 << 20  // un informe ya recortado
	MaxProposalBytes    = 16 << 20 // por proyecto; al pasarlos se van los más viejos
)

// ProposalTarget es la versión sobre la que se envía y los archivos que deja (los borrados no).
type ProposalTarget struct {
	ID      uuid.UUID
	Rev     int
	Touched map[string]bool
	// Added son, por archivo, los tramos de líneas que la versión añade (pares [desde, hasta]); solo para la cobertura.
	Added map[string][]int32
}

// ProposalReport es un informe guardado sobre una versión.
type ProposalReport struct {
	Kind, Tool, Category, By string
	CreatedAt                time.Time
	Results, Omitted         int
	LinesTotal, LinesCovered int64
	Findings                 []Result
	Files                    []FileCover
	// Added son las líneas cambiadas de los archivos de Files; Measured dice que se enviaron con el informe.
	Added    map[string][]int32
	Measured bool
	// Whole dice que de los archivos de la versión no quedó fuera ningún resultado; Omitted cuenta también los de otros.
	Whole bool
}

// cut dice que el informe llegó al tope de la propuesta y pudo dejar fuera algún resultado de la versión.
func (r ProposalReport) cut() bool {
	return !r.Whole && r.Omitted > 0 && r.Results >= MaxProposalFindings
}

type proposalData struct {
	Results  []Result           `json:"results,omitempty"`
	Files    []FileCover        `json:"files,omitempty"`
	Added    map[string][]int32 `json:"added,omitempty"`
	Measured bool               `json:"measured,omitempty"`
	Whole    bool               `json:"whole,omitempty"`
}

// ProposalResults se queda con lo de los archivos de la versión, lo más grave primero; dice cuánto quedó fuera y si de lo de
// esos archivos entró todo.
func ProposalResults(found []Result, touched map[string]bool) (kept []Result, out int, whole bool) {
	for _, f := range found {
		if touched[f.Path] {
			kept = append(kept, f)
		}
	}
	slices.SortStableFunc(kept, func(a, b Result) int { return int(a.Rank) - int(b.Rank) })
	whole = len(kept) <= MaxProposalFindings
	if !whole {
		kept = kept[:MaxProposalFindings]
	}
	return kept, len(found) - len(kept), whole
}

// SaveProposalSARIF guarda lo leído de un SARIF sobre una versión: un informe por herramienta, que sustituye al anterior.
// Quien llama comprueba que la versión es la actual y que by puede enviar.
func (s *Service) SaveProposalSARIF(ctx context.Context, p store.Project, to ProposalTarget, category string, by uuid.UUID, tools []Tool) ([]ProposalReport, error) {
	list := make([]ProposalReport, 0, len(tools))
	for _, t := range tools {
		kept, out, whole := ProposalResults(t.Results, to.Touched)
		list = append(list, ProposalReport{Kind: KindSARIF, Tool: t.Name, Category: Category(category), Findings: kept,
			Results: len(kept), Omitted: t.Omitted + out, Whole: whole && t.Omitted == 0})
	}
	return list, s.saveProposal(ctx, p, to, by, list)
}

// SaveProposalCoverage guarda la cobertura de los archivos que la versión deja.
func (s *Service) SaveProposalCoverage(ctx context.Context, p store.Project, to ProposalTarget, category, format string, by uuid.UUID, c Coverage) (ProposalReport, error) {
	r := ProposalReport{Kind: KindCoverage, Tool: format, Category: Category(category), Omitted: c.Omitted}
	for _, f := range c.Files {
		if !to.Touched[f.Path] {
			r.Omitted++
			continue
		}
		r.Files = append(r.Files, f)
		if added := to.Added[f.Path]; len(added) > 0 {
			if r.Added == nil {
				r.Added = map[string][]int32{}
			}
			r.Added[f.Path] = added
		}
		r.LinesTotal += int64(f.Total)
		r.LinesCovered += int64(f.Covered)
	}
	r.Results, r.Measured = len(r.Files), to.Added != nil
	return r, s.saveProposal(ctx, p, to, by, []ProposalReport{r})
}

func (s *Service) saveProposal(ctx context.Context, p store.Project, to ProposalTarget, by uuid.UUID, list []ProposalReport) error {
	rows := make([]store.UpsertProposalAnalysisParams, 0, len(list))
	var add int64
	for _, r := range list {
		data, err := json.Marshal(proposalData{Results: r.Findings, Files: r.Files, Added: r.Added, Measured: r.Measured, Whole: r.Whole})
		if err != nil {
			return err
		}
		if len(data) > MaxProposalData {
			return ErrTooBig
		}
		size := int64(len(data)) + rowBytes
		add += size
		rows = append(rows, store.UpsertProposalAnalysisParams{ProjectID: p.ID, ProposalID: to.ID, Rev: int32(to.Rev), Kind: r.Kind,
			Tool: r.Tool, Category: r.Category, UploadedBy: &by, Results: int32(r.Results), Omitted: int32(r.Omitted),
			LinesTotal: r.LinesTotal, LinesCovered: r.LinesCovered, Bytes: size, Data: data})
	}
	if s.Room != nil {
		if err := s.Room(ctx, p.OrgID, add); err != nil {
			return err
		}
	}
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockAnalysisProject(ctx, p.ID); err != nil {
		return err
	}
	linked, err := q.LockAnalysisLinked(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && linked != p.JigdProject {
		return ErrUnlinked
	}
	if err != nil {
		return err
	}
	if err := q.DeleteProposalAnalysisOld(ctx, store.DeleteProposalAnalysisOldParams{ProjectID: p.ID, ProposalID: to.ID, Rev: int32(to.Rev)}); err != nil {
		return err
	}
	for _, row := range rows {
		n, err := q.CountProposalAnalysisOthers(ctx, store.CountProposalAnalysisOthersParams{ProjectID: p.ID, ProposalID: to.ID,
			Rev: row.Rev, Kind: row.Kind, Tool: row.Tool, Category: row.Category})
		if err != nil {
			return err
		}
		if n >= MaxProposalReports {
			return ErrLimit
		}
		if err := q.UpsertProposalAnalysis(ctx, row); err != nil {
			return err
		}
	}
	if err := q.PruneProposalAnalysis(ctx, store.PruneProposalAnalysisParams{ProjectID: p.ID, MaxBytes: MaxProposalBytes}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ProposalEarlierRev es la versión anterior a rev que tiene informes, o 0: lo que se enseña entonces se dice que es de esa.
func (s *Service) ProposalEarlierRev(ctx context.Context, project, proposal uuid.UUID, rev int) (int, error) {
	n, err := s.Q.LatestProposalAnalysisRev(ctx, store.LatestProposalAnalysisRevParams{ProjectID: project, ProposalID: proposal, Rev: int32(rev)})
	return int(n), err
}

// ProposalReports son los informes de una versión, sin lo que está descartado en el proyecto.
func (s *Service) ProposalReports(ctx context.Context, project, proposal uuid.UUID, rev int) ([]ProposalReport, error) {
	rows, err := s.Q.ListProposalAnalysis(ctx, store.ListProposalAnalysisParams{ProjectID: project, ProposalID: proposal, Rev: int32(rev)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	gone, err := s.Q.ListProposalAnalysisDismissed(ctx, project)
	if err != nil {
		return nil, err
	}
	dismissed := make(map[[3]string]bool, len(gone))
	for _, d := range gone {
		dismissed[[3]string{d.Tool, d.Category, d.Fingerprint}] = true
	}
	out := make([]ProposalReport, 0, len(rows))
	for _, x := range rows {
		var data proposalData
		if err := json.Unmarshal(x.Data, &data); err != nil {
			return nil, err
		}
		data.Results = slices.DeleteFunc(data.Results, func(f Result) bool { return dismissed[[3]string{x.Tool, x.Category, f.Fingerprint}] })
		out = append(out, ProposalReport{Kind: x.Kind, Tool: x.Tool, Category: x.Category, By: x.UploadedHandle, CreatedAt: x.CreatedAt.Time,
			Results: int(x.Results), Omitted: int(x.Omitted), LinesTotal: x.LinesTotal, LinesCovered: x.LinesCovered,
			Findings: data.Results, Files: data.Files, Added: data.Added, Measured: data.Measured, Whole: data.Whole})
	}
	return out, nil
}
