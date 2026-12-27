package tasks

// Por qué pudo fallar una ejecución: cuándo salió bien la misma tarea por última vez y si la máquina viene fallando. La página,
// la API, MCP, `jh` y el aviso dicen lo mismo. Solo mira ejecuciones del proyecto: lo que una máquina hace en otros no se cuenta.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
	"jighub/internal/textos"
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
	// Summary es lo mismo en frases; vacío: no hay diagnóstico. Va en español; SummaryIn, en el idioma de quien lee.
	Summary []string
	said    []textos.EntregaAFrase
}

func (d *Diagnosis) say(f textos.EntregaAFrase) {
	d.Summary, d.said = append(d.Summary, f.ES()), append(d.said, f)
}

// SummaryIn es Summary en el idioma de ctx.
func (d Diagnosis) SummaryIn(ctx context.Context) []string {
	out := make([]string, len(d.said))
	for i, f := range d.said {
		out[i] = f(ctx)
	}
	return out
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
		d.say(textos.EntregaBSinBuenaAnterior.T)
	case err != nil:
		return Diagnosis{}, err
	default:
		d.LastOK = &LastOK{ID: row.ID, Tx: uint64(row.Tx), At: row.FinishedAt.Time.UTC()}
		when := d.LastOK.At.Format("2006-01-02 15:04") + " UTC"
		switch {
		case row.Tx == run.Tx:
			d.say(func(ctx context.Context) string { return textos.EntregaBMismoCambio.T(ctx, run.Tx, when) })
		case row.Tx < run.Tx:
			d.say(func(ctx context.Context) string { return textos.EntregaBUltimaBuena.T(ctx, row.Tx, when, run.Tx) })
		default:
			d.say(func(ctx context.Context) string { return textos.EntregaBYaSalioDespues.T(ctx, row.Tx, run.Tx, when) })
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
		d.say(func(ctx context.Context) string { return textos.EntregaBMaquinaSeguidas.T(ctx, run.RunnerName, bad) })
	}
	return d, nil
}
