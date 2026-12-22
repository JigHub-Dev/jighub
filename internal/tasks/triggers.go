package tasks

// Los disparadores: `on` (land, green, release) y el horario `at`/`days`. Lo automático corre sobre la punta, no una vez por
// cambio: un reloj mira cada proyecto con máquinas y compara con lo último que lanzó.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

const (
	// scheduleGrace es cuánto después de su hora puede salir todavía una tarea con horario.
	scheduleGrace = time.Hour
	// releaseWindow es cuánto después de publicarse una versión se lanzan todavía sus tareas.
	releaseWindow = time.Hour
	// maxAutoPerHour es cuántas ejecuciones por `land` o `green` de una tarea pueden llegar a correr en una hora: frena a la que
	// entra cambios y se vuelve a disparar a sí misma. Pasado el tope, la siguiente sale cuando haya hueco, con lo último.
	maxAutoPerHour = 12
)

// Las marcas dicen hasta dónde llegó lo automático (task_marks). `land` y `green` comparten una: con los dos, cada @N corre una
// vez y nunca uno más viejo que el último lanzado.
const (
	markAuto     = "auto"
	markSchedule = "schedule"
)

// markKind es la marca que deja una ejecución; vacío: no deja ninguna.
func markKind(trigger string, tx uint64) string {
	switch trigger {
	case TriggerLand, TriggerGreen:
		return markAuto
	case TriggerSchedule:
		return markSchedule
	case TriggerRelease:
		return "release:" + strconv.FormatUint(tx, 10)
	}
	return ""
}

func taskMark(ctx context.Context, q *store.Queries, project uuid.UUID, task, kind string) (store.GetTaskMarkRow, error) {
	m, err := q.GetTaskMark(ctx, store.GetTaskMarkParams{ProjectID: project, Task: task, Kind: kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.GetTaskMarkRow{}, nil
	}
	return m, err
}

// definitionsAt son las tareas del proyecto en tx, recordadas mientras no cambie el @N.
func (s *Runs) definitionsAt(ctx context.Context, p store.Project, tx uint64) (Defs, error) {
	s.mu.Lock()
	d, ok := s.loads[p.ID]
	s.mu.Unlock()
	if ok && d.Tx == tx {
		return d, nil
	}
	d, err := Load(ctx, s.Jig, p.JigdProject, tx)
	if err != nil {
		return Defs{}, err
	}
	s.mu.Lock()
	s.loads[p.ID] = d
	s.mu.Unlock()
	return d, nil
}

// Trigger lanza lo que toque en un proyecto. ctx es el de su organización y el de una tarea propia de jighub (authz.AsSystem).
func (s *Runs) Trigger(ctx context.Context, p store.Project, now time.Time) error {
	if p.ArchivedAt.Valid {
		return nil
	}
	info, err := s.Jig.ProjectInfo(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if info.Origin != nil || info.DerivedFrom != "" { // en un derivado, lo automático nace apagado
		return nil
	}
	trunks, err := s.Jig.Trunks(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	var tip, green uint64
	for _, t := range trunks.Trunks {
		if t.Name == "principal" {
			tip = t.Tip
			if t.Green != nil {
				green = *t.Green
			}
		}
	}
	if tip == 0 {
		return nil
	}
	defs, err := s.definitionsAt(ctx, p, tip)
	if errors.Is(err, ErrNoSupport) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed []error
	note := func(err error) {
		if err != nil {
			failed = append(failed, err)
		}
	}
	for _, d := range defs.Tasks {
		if d.Triggered(EventLand) {
			note(s.advance(ctx, p, d, tip, TriggerLand))
		}
		if slot, due := d.Due(now); due && now.Sub(slot) < scheduleGrace {
			note(s.scheduled(ctx, p, d, tip, slot))
		}
	}
	if green > 0 {
		at := defs
		if green != tip {
			if at, err = Load(ctx, s.Jig, p.JigdProject, green); err != nil {
				return err
			}
		}
		for _, d := range at.Tasks {
			if d.Triggered(EventGreen) {
				note(s.advance(ctx, p, d, green, TriggerGreen))
			}
		}
	}
	note(s.releases(ctx, p, now, defs))
	return errors.Join(failed...)
}

// ready dice si una tarea puede lanzarse sola: solo si alguien que administra aceptó esta definición.
func (s *Runs) ready(ctx context.Context, p store.Project, d Definition) (map[string]string, bool, error) {
	if d.Runnable() != nil {
		return nil, false, nil
	}
	ok, err := s.Secrets.Approved(ctx, p.ID, d.Name, d.Fingerprint())
	if err != nil || !ok {
		return nil, false, err
	}
	env, err := d.Env(nil)
	if err != nil {
		slog.DebugContext(ctx, "tareas: sin valores por omisión, no se lanza sola", "proyecto", p.Slug, "tarea", d.Name, "error", err)
		return nil, false, nil
	}
	values := map[string]string{}
	for _, param := range d.Params {
		values[param.Name] = env[param.EnvName()]
	}
	return values, true, nil
}

// advance es `land` y `green`: como mucho una en marcha y una esperando; la que espera se cambia por la más nueva.
func (s *Runs) advance(ctx context.Context, p store.Project, d Definition, tx uint64, trigger string) error {
	due := func(q *store.Queries) (bool, error) {
		m, err := taskMark(ctx, q, p.ID, d.Name, markAuto)
		if err != nil || uint64(m.Tx) >= tx {
			return false, err
		}
		ran, err := q.CountRanAutoTaskRuns(ctx, store.CountRanAutoTaskRunsParams{ProjectID: p.ID, Task: d.Name, Since: stamp(time.Now().Add(-time.Hour))})
		if err == nil && ran >= maxAutoPerHour {
			slog.InfoContext(ctx, "tareas: demasiadas ejecuciones solas en una hora; espera", "proyecto", p.Slug, "tarea", d.Name)
		}
		return ran < maxAutoPerHour, err
	}
	if ok, err := due(s.q); err != nil || !ok {
		return err
	}
	values, ok, err := s.ready(ctx, p, d)
	if err != nil || !ok {
		return err
	}
	// Primero se quita la que espera: preguntando a jig, para no cortar una que una máquina acaba de tomar.
	alive, err := s.q.ListAutoTaskRuns(ctx, store.ListAutoTaskRunsParams{ProjectID: p.ID, Task: d.Name})
	if err != nil {
		return err
	}
	for _, old := range alive {
		if old.State != RunQueued || uint64(old.Tx) >= tx {
			continue
		}
		if old.JobID != "" {
			if err := s.follow(ctx, p, old); err != nil {
				return err
			}
			if old, err = s.q.GetTaskRun(ctx, old.ID); err != nil {
				return err
			}
		}
		if old.State != RunQueued {
			continue
		}
		if err := s.revoke(ctx, p, old, fmt.Sprintf("La sustituyó una más nueva, sobre @%d.", tx)); err != nil {
			return err
		}
	}
	return s.launch(ctx, p, newRun{def: d, tx: tx, values: values, trigger: trigger, still: due})
}

// DropReverted cancela la automática que esperaba sobre un @N que se revirtió.
func (s *Runs) DropReverted(ctx context.Context, p store.Project, run store.TaskRun) error {
	if run.State != RunQueued || run.TriggerKind != TriggerLand && run.TriggerKind != TriggerGreen {
		return nil
	}
	log, err := s.Jig.Log(ctx, p.JigdProject, uint64(run.Tx), uint64(run.Tx), 1)
	if err != nil {
		return err
	}
	for _, r := range log.Records {
		if r.Tx == uint64(run.Tx) && r.RevertedBy != nil {
			return s.revoke(ctx, p, run, fmt.Sprintf("@%d se revirtió antes de empezar.", run.Tx))
		}
	}
	return nil
}

// once crea la ejecución si por ese suceso no se creó ya una desde since.
func (s *Runs) once(ctx context.Context, p store.Project, d Definition, tx uint64, trigger string, since time.Time) error {
	pending := func(q *store.Queries) (bool, error) {
		m, err := taskMark(ctx, q, p.ID, d.Name, markKind(trigger, tx))
		return !m.At.Valid || m.At.Time.Before(since), err
	}
	if ok, err := pending(s.q); err != nil || !ok {
		return err
	}
	values, ok, err := s.ready(ctx, p, d)
	if err != nil || !ok {
		return err
	}
	return s.launch(ctx, p, newRun{def: d, tx: tx, values: values, trigger: trigger, still: pending})
}

func (s *Runs) scheduled(ctx context.Context, p store.Project, d Definition, tip uint64, slot time.Time) error {
	return s.once(ctx, p, d, tip, TriggerSchedule, slot)
}

// releases lanza las tareas de las versiones publicadas hace poco en el tronco principal, con la definición de su @N, que tiene
// que ser la de la punta (tip): publicar una versión sobre un @N viejo no resucita una definición anterior.
func (s *Runs) releases(ctx context.Context, p store.Project, now time.Time, tip Defs) error {
	rows, err := s.q.ListReleases(ctx, store.ListReleasesParams{ProjectID: p.ID, Column2: false})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, rel := range rows {
		if !rel.PublishedAt.Valid || now.Sub(rel.PublishedAt.Time) > releaseWindow || rel.Tx <= 0 || rel.Trunk != "" && rel.Trunk != "principal" {
			continue
		}
		defs, err := Load(ctx, s.Jig, p.JigdProject, uint64(rel.Tx))
		if err != nil {
			return err
		}
		for _, d := range defs.Tasks {
			if at, ok := tip.Find(d.Name); !d.Triggered(EventRelease) || !ok || at.Fingerprint() != d.Fingerprint() {
				continue
			}
			if err := s.once(ctx, p, d, uint64(rel.Tx), TriggerRelease, rel.PublishedAt.Time); err != nil {
				return err
			}
		}
	}
	return nil
}

// launch crea una automática y la envía. Que ya no haga falta, o que esperen demasiadas, no es un fallo.
func (s *Runs) launch(ctx context.Context, p store.Project, n newRun) error {
	run, err := s.create(ctx, p, n, nil)
	if errors.Is(err, errNoNeed) {
		return nil
	}
	if isInvalid(err) {
		slog.InfoContext(ctx, "tareas: no se lanzó sola", "proyecto", p.Slug, "tarea", n.def.Name, "motivo", err)
		return nil
	}
	if err != nil {
		return err
	}
	return s.dispatch(ctx, p, run, &n.def)
}
