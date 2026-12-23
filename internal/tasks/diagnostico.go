package tasks

// Por qué pudo fallar una ejecución: cuándo salió bien la misma tarea por última vez y si la máquina viene fallando. La página,
// la API, MCP, `jh` y el aviso dicen lo mismo. Solo mira ejecuciones del proyecto: lo que una máquina hace en otros no se cuenta.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

const (
	// machineStreak es cuántas seguidas sin una buena hacen sospechar de la máquina; streakRows, cuántas se miran.
	machineStreak = 3
	streakRows    = 20
)

// LastOK es la última buena anterior de la misma tarea con los mismos parámetros.
type LastOK struct {
	ID uuid.UUID
	Tx uint64
	At time.Time
}

// Diagnosis es lo que se sabe de una que falló o perdió la máquina. El valor cero es el de las demás.
type Diagnosis struct {
	LastOK *LastOK // nil: ninguna guardada
	// MachineFailures son las seguidas que lleva la máquina sin una buena, contando esta, cuando son de tareas distintas y al
	// menos machineStreak; 0: nada que señalar.
	MachineFailures int
	// Summary es lo mismo en frases; vacío: no hay diagnóstico.
	Summary []string
}

// Changed dice si entre la última buena y esta el código avanzó: hay algo que comparar.
func (d Diagnosis) Changed(run store.TaskRun) bool {
	return d.LastOK != nil && d.LastOK.Tx < uint64(run.Tx)
}

// Diagnose mira una ejecución que falló o perdió la máquina después de empezar.
func (s *Runs) Diagnose(ctx context.Context, p store.Project, run store.TaskRun) (Diagnosis, error) {
	var d Diagnosis
	if run.State != RunFailed && run.State != RunLost || !run.StartedAt.Valid {
		return d, nil
	}
	row, err := s.q.LastOKTaskRunBefore(ctx, store.LastOKTaskRunBeforeParams{ProjectID: p.ID, Task: run.Task, Params: run.Params, CreatedAt: run.CreatedAt})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		d.Summary = append(d.Summary, "No queda guardada ninguna ejecución anterior buena de esta tarea con los mismos parámetros.")
	case err != nil:
		return Diagnosis{}, err
	default:
		d.LastOK = &LastOK{ID: row.ID, Tx: uint64(row.Tx), At: row.FinishedAt.Time.UTC()}
		when := d.LastOK.At.Format("2006-01-02 15:04") + " UTC"
		switch {
		case row.Tx == run.Tx:
			d.Summary = append(d.Summary, fmt.Sprintf("El mismo @%d salió bien el %s con los mismos parámetros: el código no cambió; mira la máquina o algo de fuera.", run.Tx, when))
		case row.Tx < run.Tx:
			d.Summary = append(d.Summary, fmt.Sprintf("La última vez que salió bien con los mismos parámetros fue sobre @%d, el %s: mira lo que entró hasta @%d.", row.Tx, when, run.Tx))
		default:
			d.Summary = append(d.Summary, fmt.Sprintf("Ya había salido bien sobre @%d, posterior a este @%d, el %s.", row.Tx, run.Tx, when))
		}
	}
	if run.RunnerID == nil || !run.FinishedAt.Valid {
		return d, nil
	}
	outcomes, err := s.q.ListMachineOutcomes(ctx, store.ListMachineOutcomesParams{ProjectID: p.ID, RunnerID: *run.RunnerID, Until: run.FinishedAt, MaxRows: streakRows})
	if err != nil {
		return Diagnosis{}, err
	}
	bad, names := 0, map[string]bool{}
	for _, o := range outcomes {
		if o.State == RunOK {
			break
		}
		bad++
		names[o.Task] = true
	}
	// Una sola tarea que falla varias veces es más probablemente el código que la máquina.
	if bad >= machineStreak && len(names) > 1 {
		d.MachineFailures = bad
		d.Summary = append(d.Summary, fmt.Sprintf("La máquina «%s» llevaba %d ejecuciones seguidas de este proyecto sin una buena, de tareas distintas: puede ser ella (disco lleno, una herramienta que falta) y no el código.", run.RunnerName, bad))
	}
	return d, nil
}
