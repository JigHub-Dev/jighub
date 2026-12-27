package tasks

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Por qué una ejecución en espera no arranca (docs/diseno/TAREAS-EN-RUNNERS.md, «Por qué no arranca»). Mira lo mismo que el
// envío y que jig al repartir, sin cambiar nada: la página, la API, MCP y `jh` dicen lo mismo. Perder el permiso o la
// aprobación no es esperar: la ejecución se cancela y lo dice su `detail`.

// tasksTag es la etiqueta que anuncia un runner arrancado con `--tasks`; jig no da una tarea a quien no la tenga.
const tasksTag = "jig-tasks"

// Los códigos de Wait.
const (
	WaitCanceling = "canceling"   // se pidió cancelar
	WaitProject   = "project"     // archivado o sin enlazar con jig
	WaitNeeds     = "needs"       // otra tarea no ha salido bien en ese @N
	WaitTurn      = "concurrency" // otra de su grupo (o la automática anterior) va delante
	WaitSending   = "sending"     // jighub aún no la tiene en la cola de jig
	WaitMachines  = "no_machines" // el proyecto no tiene ninguna máquina que pueda correrlo
	WaitOffline   = "offline"     // ninguna conectada
	WaitLabels    = "no_label"    // ninguna conectada anuncia todo lo que pide
	WaitBusy      = "busy"        // las que pueden están ocupadas
	WaitCooldown  = "cooldown"    // jig no les da trabajo un rato
	WaitSoon      = "pending"     // hay una libre: sale enseguida
	WaitUnknown   = "unknown"     // jig no dijo cómo están las máquinas
)

// Wait es el motivo. Code vacío: la ejecución no está esperando.
type Wait struct {
	Code   string
	Reason string
	// Needs son las tareas que faltan; Labels, las etiquetas que pide; Missing, las que ninguna conectada anuncia.
	Needs, Labels, Missing []string
	Ahead                  uuid.UUID // la ejecución que va delante; cero: ninguna
	ExpiresAt              time.Time // cuándo caduca si nadie la toma
	say                    textos.EntregaAFrase
}

// ReasonIn es Reason en el idioma de ctx (Reason va en español: la API).
func (w Wait) ReasonIn(ctx context.Context) string {
	if w.say == nil {
		return w.Reason
	}
	return w.say(ctx)
}

// NoMachine es lo que se dice cuando nada corre solo porque el proyecto no tiene máquina.
const NoMachine = "El proyecto no tiene ninguna máquina registrada: lo que corre solo no se lanza. Quien lo administra registra una con «jig runner login» y la arranca con «jig runner --tasks» (hoy, también --tasks-unconfined)." // idioma: no (NoMachines da la traducción)

// NoMachines es NoMachine si eso es lo que pasa, y "" si no: el reloj solo mira los proyectos con alguna máquina registrada
// (ListTaskProjects) y, sin ninguna, no llega a crear una ejecución que diga por qué espera. Las máquinas son cosa de los
// miembros: quien llama lo comprueba. En un proyecto archivado o derivado nada corre solo aunque la registren: no se dice.
func (s *Runs) NoMachines(ctx context.Context, p store.Project, defs []Definition) (string, error) {
	if p.ArchivedAt.Valid || !slices.ContainsFunc(defs, func(d Definition) bool { return d.Problem == "" && d.Automatic() }) {
		return "", nil
	}
	rows, err := s.q.ListTaskRunners(ctx, p.ID)
	if err != nil || len(rows) > 0 {
		return "", err
	}
	if info, err := s.Jig.ProjectInfo(ctx, p.JigdProject); err == nil && info.Origin != nil {
		return "", nil
	}
	return textos.EntregaETareaSinMaquina.T(ctx), nil
}

type runnerLister interface {
	RunnerList(ctx context.Context, project string) ([]jigd.LiveRunner, error)
}

// Why dice por qué run no arranca. Con una que no está en espera devuelve el valor cero.
func (s *Runs) Why(ctx context.Context, p store.Project, run store.TaskRun) (Wait, error) {
	if run.State != RunQueued {
		return Wait{}, nil
	}
	w := Wait{ExpiresAt: run.CreatedAt.Time.Add(maxWait).UTC()}
	say := func(code string, why textos.EntregaAFrase) (Wait, error) {
		w.Code, w.Reason, w.say = code, why.ES(), why
		return w, nil
	}
	switch {
	case run.CancelAt.Valid:
		return say(WaitCanceling, textos.EntregaEPidioCancelar.T)
	case p.ArchivedAt.Valid:
		return say(WaitProject, textos.EntregaEProyectoArchivado.T)
	case p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil:
		return say(WaitProject, textos.EntregaEProyectoSinEnlace.T)
	}
	if !run.DispatchedAt.Valid {
		unmet, err := s.Unmet(ctx, p.ID, run.Needs, uint64(run.Tx))
		if err != nil {
			return w, err
		}
		if len(unmet) > 0 {
			var names []string
			for _, n := range unmet {
				w.Needs = append(w.Needs, n.Task)
				names = append(names, "«"+n.Task+"»")
			}
			return say(WaitNeeds, func(ctx context.Context) string {
				return textos.EntregaEEsperaQueSalga.T(ctx, run.Tx, strings.Join(names, ", "))
			})
		}
		if run.ConcurrencyGroup != "" {
			ahead, err := s.q.GetTaskTurn(ctx, store.GetTaskTurnParams{ProjectID: p.ID, ConcurrencyGroup: run.ConcurrencyGroup,
				ID: run.ID, CreatedAt: run.CreatedAt})
			switch {
			case err == nil:
				w.Ahead = ahead.ID
				return say(WaitTurn, func(ctx context.Context) string {
					return textos.EntregaEEsperaTurno.T(ctx, run.ConcurrencyGroup, ahead.Task, ahead.Tx)
				})
			case !errors.Is(err, pgx.ErrNoRows):
				return w, err
			}
		}
		if run.TriggerKind == TriggerLand || run.TriggerKind == TriggerGreen {
			others, err := s.q.ListAutoTaskRuns(ctx, store.ListAutoTaskRunsParams{ProjectID: p.ID, Task: run.Task})
			if err != nil {
				return w, err
			}
			for _, o := range others {
				if o.ID != run.ID && o.State == RunRunning {
					w.Ahead = o.ID
					return say(WaitTurn, func(ctx context.Context) string {
						return textos.EntregaEEsperaAutomatica.T(ctx, o.Task, o.Tx)
					})
				}
			}
		}
	}
	if run.JobID == "" {
		return say(WaitSending, textos.EntregaETodaviaNoEnCola.T)
	}
	return s.whyNoMachine(ctx, p, run, w)
}

// whyNoMachine explica una que ya está en la cola de jig: qué máquina falta.
func (s *Runs) whyNoMachine(ctx context.Context, p store.Project, run store.TaskRun, w Wait) (Wait, error) {
	say := func(code string, why textos.EntregaAFrase) (Wait, error) {
		w.Code, w.Reason, w.say = code, why.ES(), why
		return w, nil
	}
	w.Labels = []string{tasksTag}
	// Sin poder leer la definición de su @N se miran solo las etiquetas que pone jighub.
	if d, err := s.definitionOf(ctx, p, run); err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo leer la definición de la que espera", "ejecución", run.ID, "error", err) // idioma: no (registro)
	} else if d != nil {
		w.Labels = append(w.Labels, d.RunsOn...)
	}
	if len(run.SecretNames) > 0 {
		w.Labels = append(w.Labels, secretsTag)
	}
	slices.Sort(w.Labels)
	w.Labels = slices.Compact(w.Labels)

	var live []jigd.LiveRunner
	answered := false
	if jd, ok := s.Jig.(runnerLister); ok {
		list, err := jd.RunnerList(authz.AsSystem(ctx), p.JigdProject)
		if err != nil {
			slog.WarnContext(ctx, "tareas: jig no dijo qué máquinas hay", "proyecto", p.Slug, "error", err) // idioma: no (registro)
		}
		live, answered = list, err == nil
	}
	now := time.Now()
	fleet, err := runners.TestersOf(s.q).Fleet(ctx, p, live, answered, now)
	if err != nil {
		return w, err
	}
	var can, online []runners.Machine
	for _, m := range fleet.Machines {
		if m.CanRun {
			can = append(can, m)
		}
	}
	for _, m := range append(slices.Clone(can), fleet.Others...) {
		if m.Online {
			online = append(online, m)
		}
	}
	start := func(ctx context.Context) string { return textos.EntregaESeArrancaCon.T(ctx, startFlags(ctx, run)) }
	switch {
	case len(can) == 0 && len(fleet.Others) == 0:
		if len(fleet.Machines) > 0 {
			return say(WaitMachines, textos.EntregaENadieConPermiso.T)
		}
		return say(WaitMachines, func(ctx context.Context) string {
			return textos.EntregaESinNingunaMaquina.T(ctx, start(ctx))
		})
	case len(online) == 0:
		var last *runners.Machine
		for k := range can {
			if last == nil || can[k].LastSeen.After(last.LastSeen) {
				last = &can[k]
			}
		}
		if last == nil || last.LastSeen.IsZero() {
			return say(WaitOffline, func(ctx context.Context) string {
				return textos.EntregaESinSenales.T(ctx, start(ctx))
			})
		}
		return say(WaitOffline, func(ctx context.Context) string {
			return textos.EntregaEUltimaSenal.T(ctx, last.Name, last.LastSeen.Format("2006-01-02 15:04"))
		})
	case !fleet.Live:
		return say(WaitUnknown, textos.EntregaESinEtiquetas.T)
	}
	var fit []runners.Machine
	for _, m := range online {
		if len(without(w.Labels, m.Labels)) == 0 {
			fit = append(fit, m)
		}
	}
	if len(fit) == 0 {
		// Lo que falta: lo que no anuncia ninguna; si cada etiqueta está en alguna, lo que le falta a la que más tiene.
		var all []string
		for _, m := range online {
			all = append(all, m.Labels...)
		}
		w.Missing = without(w.Labels, all)
		if len(w.Missing) == 0 {
			w.Missing = without(w.Labels, online[0].Labels)
			for _, m := range online[1:] {
				if x := without(w.Labels, m.Labels); len(x) < len(w.Missing) {
					w.Missing = x
				}
			}
		}
		takes := slices.Contains(w.Missing, tasksTag)
		labels, missing := strings.Join(w.Labels, ", "), strings.Join(w.Missing, ", ")
		return say(WaitLabels, func(ctx context.Context) string {
			hint := ""
			if takes {
				hint = textos.EntregaEMaquinaTomaTareas.T(ctx, start(ctx))
			}
			return textos.EntregaENadieAnuncia.T(ctx, labels, missing, hint)
		})
	}
	busy := 0
	for _, m := range fit {
		switch {
		case m.Busy:
			busy++
		case m.Cooldown.IsZero():
			return say(WaitSoon, textos.EntregaEHayUnaLibre.T)
		}
	}
	if busy > 0 {
		return say(WaitBusy, textos.EntregaEMaquinasOcupadas.T)
	}
	return say(WaitCooldown, textos.EntregaEMaquinasCastigadas.T)
}

// startFlags son las opciones de `jig runner` que la ejecución pide.
func startFlags(ctx context.Context, run store.TaskRun) string {
	if len(run.SecretNames) > 0 {
		return textos.EntregaEOpcionesSecretos.T(ctx)
	}
	return textos.EntregaEOpcionesTareas.T(ctx)
}

// without son las de want que no están en have.
func without(want, have []string) []string {
	var out []string
	for _, x := range want {
		if !slices.Contains(have, x) {
			out = append(out, x)
		}
	}
	return out
}
