package parte

// Cuánto corrieron las pruebas y qué se desplegó en el periodo. Las corridas de verificación son del tronco y no de un
// agente: en el informe de uno van solo las tareas que corrieron a su nombre y los despliegues que pidió.

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/atasco"
	"jighub/internal/store"
)

const maxDeploys = 20

// Runs son las corridas que hubo en un periodo: cuántas, cuántas en rojo y cuánto sumaron.
type Runs struct {
	Count, Failed int
	Took          time.Duration
}

// VerifySentence son las corridas de verificación del tronco; «» si no hubo.
func (r Runs) VerifySentence() string {
	return r.sentence("corrida de verificación", "corridas de verificación", "en rojo", "en rojo")
}

// TaskSentence son las ejecuciones de tareas en runners; «» si no hubo.
func (r Runs) TaskSentence() string {
	return r.sentence("ejecución de tareas", "ejecuciones de tareas", "fallida", "fallidas")
}

func (r Runs) sentence(one, many, badOne, badMany string) string {
	if r.Count == 0 {
		return ""
	}
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	out := count(r.Count, one, many)
	if r.Failed > 0 {
		out += ", " + count(r.Failed, badOne, badMany)
	}
	took := atasco.Span(r.Took)
	if r.Took < time.Minute {
		took = strconv.Itoa(int(r.Took/time.Second)) + " s"
	}
	return out + ", " + took + " en total"
}

// Deploy es un despliegue pedido o terminado en el periodo.
type Deploy struct {
	ID            uuid.UUID
	Environment   string
	Tx            uint64
	State         string
	Rollback      bool
	By, DecidedBy string
	At, Finished  time.Time
}

// Sentence dice qué se pidió, cómo está, quién lo pidió y quién lo decidió.
func (d Deploy) Sentence() string {
	out := change(d.Tx) + " en " + d.Environment
	if d.Rollback {
		out = "vuelta a " + out
	}
	out += ": " + strings.ReplaceAll(d.State, "_", " ")
	if d.By != "" {
		out += ", lo pidió " + d.By
	}
	if d.DecidedBy != "" && d.DecidedBy != d.By {
		out += ", lo decidió " + d.DecidedBy
	}
	return out
}

// verifyRuns suma las corridas del verificador que empezaron en el periodo.
func (g *one) verifyRuns() error {
	x, err := g.Q.ReportVerify(g.ctx, store.ReportVerifyParams{ProjectID: g.p.ID, SinceMs: g.per.Since.UnixMilli(), UntilMs: g.per.Until.UnixMilli()})
	if err != nil {
		return err
	}
	g.out.Verify = Runs{Count: int(x.Runs), Failed: int(x.Red), Took: time.Duration(x.DurationMs) * time.Millisecond}
	return nil
}

// taskRuns suma las tareas que terminaron en el periodo: las de agent o, con nil, todas.
func (g *one) taskRuns(agent *uuid.UUID) (Runs, error) {
	x, err := g.Q.ReportTaskRuns(g.ctx, store.ReportTaskRunsParams{ProjectID: g.p.ID, Agent: agent, Since: stamp(g.per.Since), Until: stamp(g.per.Until)})
	if err != nil {
		return Runs{}, err
	}
	return Runs{Count: int(x.Runs), Failed: int(x.Failed), Took: time.Duration(x.DurationMs) * time.Millisecond}, nil
}

// deploys son los despliegues pedidos o terminados en el periodo: los que pidió agent o, con nil, todos.
func (g *one) deploys(agent *uuid.UUID) ([]Deploy, error) {
	rows, err := g.Q.ReportDeployments(g.ctx, store.ReportDeploymentsParams{ProjectID: g.p.ID, Agent: agent, Since: stamp(g.per.Since),
		Until: stamp(g.per.Until), MaxRows: maxDeploys})
	if err != nil {
		return nil, err
	}
	var out []Deploy
	for _, x := range rows {
		out = append(out, Deploy{ID: x.ID, Environment: x.Environment, Tx: uint64(x.Tx), State: x.State, Rollback: x.Rollback,
			By: Line(x.RequestedBy), DecidedBy: Line(x.DecidedBy), At: x.CreatedAt.Time, Finished: x.FinishedAt.Time})
	}
	return out, nil
}

// ran junta, para el parte de un proyecto, las corridas y los despliegues.
func (g *one) ran() error {
	if err := g.verifyRuns(); err != nil {
		return err
	}
	var err error
	if g.out.Tasks, err = g.taskRuns(nil); err != nil {
		return err
	}
	g.out.Deploys, err = g.deploys(nil)
	return err
}

func runLines(runs ...string) []string {
	var out []string
	for _, s := range runs {
		if s != "" {
			out = append(out, "- "+s)
		}
	}
	return out
}

func deployLines(items []Deploy) []string {
	var out []string
	for _, d := range items {
		out = append(out, "- "+Join(when(d.At), d.Sentence()))
	}
	return out
}
