package porrevisar

// La señal de pruebas de la cola: cuántas fallan en lo que se pide revisar, según los resultados enviados (internal/testresults).
// Solo informa, y se ve con el mismo permiso que el análisis.

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// failedTests pone en las filas de código cuántas pruebas fallan. may dice dónde se ven; si la consulta falla, sin señal.
func (s Service) failedTests(ctx context.Context, may map[uuid.UUID]bool, changeProjects []uuid.UUID, txs []int64,
	propProjects []uuid.UUID, numbers []int32, q *Queue) {
	found := map[signalKey]int{}
	if len(numbers) > 0 {
		rows, err := s.Q.CountTestSignalProposals(ctx, store.CountTestSignalProposalsParams{ProjectIds: propProjects, Numbers: numbers})
		if err != nil {
			slog.WarnContext(ctx, "cola de revisión: pruebas de propuestas", "error", err)
		}
		for _, r := range rows {
			found[signalKey{project: r.ProjectID, number: int(r.Number)}] = int(r.Failed)
		}
	}
	if len(txs) > 0 {
		rows, err := s.Q.CountTestSignalChanges(ctx, store.CountTestSignalChangesParams{ProjectIds: changeProjects, Txs: txs})
		if err != nil {
			slog.WarnContext(ctx, "cola de revisión: pruebas de cambios", "error", err)
		}
		for _, r := range rows {
			found[signalKey{project: r.ProjectID, tx: uint64(r.Tx)}] = int(r.Failed)
		}
	}
	for i, it := range q.Items {
		if reviewsCode(it.Kind) && may[it.Project] {
			q.Items[i].TestsFailed = found[signalKey{it.Project, it.Number, it.Tx}]
		}
	}
}

// testSignal es la señal de pruebas en palabras; vacía si no falla ninguna.
func (it Item) testSignal() string {
	switch it.TestsFailed {
	case 0:
		return ""
	case 1:
		return "1 prueba falla"
	}
	return strconv.Itoa(it.TestsFailed) + " pruebas fallan"
}
