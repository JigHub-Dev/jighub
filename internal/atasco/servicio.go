package atasco

// La pasada: reunir lo que jig y jighub saben de un proyecto, juzgarlo (atasco.go), abrir y cerrar episodios y avisar.
// La lanza el trabajo periódico `stall_alerts` (internal/jobs/atasco.go).

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/claves"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

const (
	// Every es cada cuánto se mira: los umbrales más cortos son de 15 minutos.
	Every = 5 * time.Minute

	activeWindow = 7 * 24 * time.Hour  // un proyecto sin cambios, cola ni alertas en este tiempo no se mira
	keepClosed   = 90 * 24 * time.Hour // lo que se guarda un episodio cerrado
	logDepth     = 500                 // registros del tronco que se leen
	firstEvents  = 5000                // eventos del diario que se leen la primera vez
	eventPages   = 50                  // páginas de 1000 por pasada
	maxPaths     = 500                 // archivos con choques que se recuerdan
	maxMarks     = MaxRepeat           // choques que se recuerdan de cada uno
	checkTimeout = 30 * time.Second
	principal    = "principal"
)

// Jig es lo que se le pregunta a jig; lo cumple *jigd.Client.
type Jig interface {
	Folders(ctx context.Context, project string) (jigd.Folders, error)
	Board(ctx context.Context, project string) (jigd.Board, error)
	Queue(ctx context.Context, project string) (jigd.Queue, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	LogFiltered(ctx context.Context, project, path, agent, since string, limit int) (jigd.LogResult, error)
	VerifyFull(ctx context.Context, project string) (jigd.VerifyFull, error)
	Events(ctx context.Context, project string, after int64, waitMs int) (jigd.EventsResult, error)
	EventsAfter(ctx context.Context, project string, after int64, limit int) (jigd.EventsResult, error)
	Freezes(ctx context.Context, project string) ([]jigd.JigFreeze, error)
}

// runnerLister dice qué máquinas hay conectadas; lo cumple *jigd.Client. Sin él, la alerta no lo dice.
type runnerLister interface {
	RunnerList(ctx context.Context, project string) ([]jigd.LiveRunner, error)
}

// Publisher avisa; lo cumple *notify.Hub.
type Publisher interface {
	Publish(ctx context.Context, ev notify.Event) (bool, error)
}

// Service mira los proyectos.
type Service struct {
	Q   store.Querier
	JD  Jig
	Hub Publisher
	Now func() time.Time

	seen sync.Map // proyecto (uuid.UUID) -> seenTrunk
}

func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()} }

// SettingsOf son los umbrales del proyecto; custom dice si alguien los puso o son los de fábrica.
func SettingsOf(ctx context.Context, q store.Querier, project uuid.UUID) (set Settings, custom bool, err error) {
	row, err := q.StallSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return Defaults(), false, nil
	} else if err != nil {
		return Settings{}, false, err
	}
	return Settings{NoLandMinutes: int(row.NoLandMinutes), RedMinutes: int(row.RedMinutes), RevertPercent: int(row.RevertPercent), Repeat: int(row.RepeatCount),
		RunnerMinutes: int(row.RunnerMinutes)}, true, nil
}

// SaveSettings guarda los umbrales. Que quien los pone sea una persona con los ajustes lo comprueba quien llama.
func SaveSettings(ctx context.Context, q store.Querier, project, by uuid.UUID, set Settings) error {
	if err := set.Validate(); err != nil {
		return err
	}
	return q.StallSettingsSet(ctx, store.StallSettingsSetParams{ProjectID: project, NoLandMinutes: int32(set.NoLandMinutes),
		RedMinutes: int32(set.RedMinutes), RevertPercent: int32(set.RevertPercent), RepeatCount: int32(set.Repeat),
		RunnerMinutes: int32(set.RunnerMinutes), UpdatedBy: &by})
}

// List son las alertas del proyecto, las abiertas primero. Que quien lee sea miembro lo comprueba quien llama.
func List(ctx context.Context, q store.Querier, project uuid.UUID, limit int) ([]store.StallAlert, error) {
	return q.StallAlertList(ctx, store.StallAlertListParams{ProjectID: project, MaxRows: int32(limit)})
}

// CheckedAt es cuándo se miró el proyecto por última vez; cero: todavía no.
func CheckedAt(ctx context.Context, q store.Querier, project uuid.UUID) (time.Time, error) {
	row, err := q.StallWatch(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	} else if err != nil {
		return time.Time{}, err
	}
	return row.CheckedAt.Time, nil
}

// Sweep mira todos los proyectos en los que puede haber algo atascado, cada uno con su organización. El fallo de uno no deja
// sin mirar a los demás.
func (s *Service) Sweep(ctx context.Context) error {
	all := rls.Maintenance(ctx, "alertas de atasco: qué proyectos de todas las organizaciones hay que mirar") // idioma: no
	ids, err := s.Q.StallCandidates(all, stamp(s.clock().Add(-activeWindow)))
	if err != nil {
		return err
	}
	s.forgetTrunks(ids)
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p, err := s.Q.GetProjectByID(all, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		one, cancel := context.WithTimeout(rls.WithOrg(ctx, p.OrgID), checkTimeout)
		if err := s.Check(one, p); err != nil {
			slog.Warn("alertas de atasco: no se pudo mirar el proyecto", "proyecto", p.Slug, "error", err)
		}
		cancel()
	}
	return nil
}

type mark struct {
	Ms    int64  `json:"ms"`
	Agent string `json:"a,omitempty"`
}

type watch struct {
	cursor       int64
	conflicts    map[string][]mark
	workingSince time.Time
}

func (s *Service) load(ctx context.Context, project uuid.UUID) (watch, error) {
	st := watch{conflicts: map[string][]mark{}}
	row, err := s.Q.StallWatch(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	st.cursor = row.EventCursor
	if row.WorkingSince.Valid {
		st.workingSince = row.WorkingSince.Time
	}
	if err := json.Unmarshal(row.Conflicts, &st.conflicts); err != nil || st.conflicts == nil {
		st.conflicts = map[string][]mark{}
	}
	return st, nil
}

// Check mira un proyecto: abre los episodios nuevos, avisa una vez y cierra los que ya pasaron.
func (s *Service) Check(ctx context.Context, p store.Project) error {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil // no se sabe nada de él: ni se abre ni se cierra
	}
	now := s.clock()
	open, err := s.Q.StallOpenAlerts(ctx, p.ID)
	if err != nil {
		return err
	}
	set, _, err := SettingsOf(ctx, s.Q, p.ID)
	if err != nil {
		return err
	}
	st, err := s.load(ctx, p.ID)
	if err != nil {
		return err
	}
	var facts Facts
	if p.ArchivedAt.Valid {
		set = Settings{} // archivado: nada que vigilar, y lo abierto se cierra
	} else {
		facts = s.gather(ctx, p, set, &st, now)
	}
	openKinds := map[string]bool{}
	for _, a := range open {
		openKinds[a.Kind] = true
	}
	if err := s.apply(ctx, p, open, Judge(now, set, facts, openKinds), facts.Unknown, now); err != nil {
		return err
	}
	raw, err := json.Marshal(st.conflicts)
	if err != nil {
		return err
	}
	if err := s.Q.StallWatchSet(ctx, store.StallWatchSetParams{ProjectID: p.ID, EventCursor: st.cursor, Conflicts: raw,
		WorkingSince: stamp(st.workingSince), CheckedAt: stamp(now)}); err != nil {
		return err
	}
	return s.Q.StallAlertPrune(ctx, store.StallAlertPruneParams{ProjectID: p.ID, Before: stamp(now.Add(-keepClosed))})
}

// gather reúne solo lo que las alertas encendidas necesitan. Lo que no se puede leer se apunta en Unknown.
func (s *Service) gather(ctx context.Context, p store.Project, set Settings, st *watch, now time.Time) Facts {
	f := Facts{Unknown: map[string]bool{}}
	unknown := func(what string, err error, kinds ...string) {
		slog.Warn("alertas de atasco: fuente sin leer", "fuente", what, "proyecto", p.Slug, "error", err)
		for _, k := range kinds {
			f.Unknown[k] = true
		}
	}

	var records []entry
	if set.NoLandMinutes > 0 || set.RevertPercent > 0 {
		var err error
		if records, err = s.trunk(ctx, p); err != nil {
			unknown("el tronco", err, NoLand, Reverts) // idioma: no
		}
	}
	if set.NoLandMinutes <= 0 {
		st.workingSince = time.Time{}
	} else if !f.Unknown[NoLand] {
		if w, err := s.work(ctx, p, st, lastEntry(records), now); err != nil {
			unknown("la cola y las carpetas", err, NoLand) // idioma: no
		} else {
			f.Work = w
		}
	}
	if set.RevertPercent > 0 && !f.Unknown[Reverts] {
		f.Hour = lastHour(records, now)
	}

	if set.RedMinutes > 0 {
		v, err := s.JD.VerifyFull(ctx, p.JigdProject)
		switch {
		case err != nil:
			unknown("la verificación", err, Red) // idioma: no
		case v.Incident != nil && v.Incident.OpenedMs > 0:
			f.Incident = &Incident{ID: v.Incident.ID, Since: time.UnixMilli(v.Incident.OpenedMs), Summary: claves.Redact(cmp.Or(v.Incident.Summary, v.Incident.Reason))}
		}
	}

	if set.RunnerMinutes > 0 {
		if q, err := s.runnerQueue(ctx, p, time.Duration(set.RunnerMinutes)*time.Minute, now); err != nil {
			unknown("las tareas en espera", err, RunnerWait) // idioma: no
		} else {
			f.Runners = q
		}
	}

	if set.Repeat <= 0 {
		st.cursor, st.conflicts = 0, map[string][]mark{}
		return f
	}
	if files, err := s.files(ctx, p.JigdProject, set.Repeat, st, now); err != nil {
		unknown("los choques", err, File) // idioma: no
	} else {
		f.Files = files
	}
	rows, err := s.Q.StallIssueStreaks(ctx, store.StallIssueStreaksParams{ProjectID: p.ID, MaxTries: issues.QueueMaxTries, MinTries: int32(set.Repeat)})
	if err != nil {
		unknown("la cola de agentes", err, Issue) // idioma: no
	}
	for _, r := range rows {
		f.Issues = append(f.Issues, IssueStreak{Number: int(r.Number), Tries: int(r.Tries), Exhausted: int(r.Tries) >= int(r.MaxTries)})
	}
	return f
}

// runnerQueue son las tareas que ninguna máquina ha tomado; nil si no hay. A jig solo se le pregunta por las máquinas cuando
// ya llevan margin, que es cuando se va a avisar.
func (s *Service) runnerQueue(ctx context.Context, p store.Project, margin time.Duration, now time.Time) (*RunnerQueue, error) {
	row, err := s.Q.StallRunnerQueue(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	out := &RunnerQueue{Count: int(row.Waiting), Since: row.DispatchedAt.Time, Task: row.Task, Tx: uint64(row.Tx)}
	if jd, ok := s.JD.(runnerLister); ok && now.Sub(out.Since) >= margin {
		if live, err := jd.RunnerList(ctx, p.JigdProject); err != nil {
			slog.Warn("alertas de atasco: jig no dijo qué máquinas hay", "proyecto", p.Slug, "error", err)
		} else {
			out.Connected, out.Asked = len(live), true
		}
	}
	return out, nil
}

// lastEntry es cuándo entró lo último. Una reversión no cuenta como que entra algo. Si todo lo leído son reversiones, lo último
// es anterior a la más vieja.
func lastEntry(records []entry) time.Time {
	var oldest int64
	for _, r := range records { // del más nuevo al más viejo
		if r.kind != "revert" {
			return time.UnixMilli(r.ms)
		}
		oldest = r.ms
	}
	if oldest == 0 {
		return time.Time{}
	}
	return time.UnixMilli(oldest)
}

// lastHour cuenta lo entrado y lo revertido en la última hora.
func lastHour(records []entry, now time.Time) Hour {
	var h Hour
	authors := map[uint64]string{}
	for _, r := range records {
		authors[r.tx] = r.agent
	}
	cutoff := now.Add(-time.Hour).UnixMilli()
	for _, r := range records {
		if r.ms < cutoff {
			continue
		}
		switch r.kind {
		case "land":
			h.Lands++
		case "revert":
			h.Reverts++
			if at := time.UnixMilli(r.ms); h.Since.IsZero() || at.Before(h.Since) {
				h.Since = at
			}
			if r.of != nil {
				h.Agents = addName(h.Agents, authors[*r.of])
			}
		}
	}
	return h
}

// work mira si hay trabajo y agentes activos, y desde cuándo sin interrupción.
func (s *Service) work(ctx context.Context, p store.Project, st *watch, entered, now time.Time) (Work, error) {
	folders, err := s.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		return Work{}, err
	}
	board, boardErr := s.JD.Board(ctx, p.JigdProject)
	if boardErr != nil {
		board = jigd.Board{} // sin tablero quedan las fotos
	}
	queue, err := s.JD.Queue(ctx, p.JigdProject)
	if err != nil {
		return Work{}, err
	}
	waiting, err := s.Q.StallQueueWork(ctx, store.StallQueueWorkParams{ProjectID: p.ID, MaxTries: issues.QueueMaxTries})
	if err != nil {
		return Work{}, err
	}
	w := Work{LastEntry: entered, Queued: int(waiting.Queued), Waiting: len(queue.Waiting)}

	signs := vistazo.Signs(folders.Folders, board, now)
	var active, oldest time.Time // desde cuándo hay un agente activo y desde cuándo hay trabajo
	for _, f := range folders.Folders {
		sign, busy := signs[f.Folder]
		if !busy || sign.Stalled || sign.NoSignal || f.Agent == nil {
			continue
		}
		w.Agents = addName(w.Agents, *f.Agent)
		active = earliest(active, sign.Since)
	}
	if waiting.Queued > 0 && waiting.Oldest.Valid {
		oldest = waiting.Oldest.Time
	}
	for _, x := range queue.Waiting {
		oldest = earliest(oldest, now.Add(-time.Duration(x.SinceMs)*time.Millisecond))
	}
	if queue.Running != nil {
		oldest = earliest(oldest, time.UnixMilli(queue.Running.StartedMs))
	}

	pending := w.Queued > 0 || w.Waiting > 0 || queue.Running != nil
	// Solo con las fotos un agente puede parecer parado sin estarlo: sin tablero, «no hay ninguno» no se sabe, y con eso no se
	// cierra la alerta abierta.
	if boardErr != nil && pending && len(w.Agents) == 0 {
		return Work{}, boardErr
	}
	w.Busy = pending && len(w.Agents) > 0
	if w.Busy {
		paused, err := s.paused(ctx, p, now)
		if err != nil {
			return Work{}, err
		}
		w.Busy = !paused
	}
	switch {
	case !w.Busy:
		st.workingSince = time.Time{}
	case st.workingSince.IsZero():
		// La primera vez que se ve: desde que coinciden el trabajo y el agente activo más antiguos.
		st.workingSince = active
		if oldest.After(st.workingSince) {
			st.workingSince = oldest
		}
		if st.workingSince.IsZero() {
			st.workingSince = now
		}
	}
	w.Since = st.workingSince
	return w, nil
}

func earliest(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// paused: que no entre nada es lo que alguien pidió, porque paró el enjambre o congeló el tronco.
func (s *Service) paused(ctx context.Context, p store.Project, now time.Time) (bool, error) {
	if _, err := s.Q.GetProjectHalt(ctx, p.ID); err == nil {
		return true, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	windows, err := s.JD.Freezes(ctx, p.JigdProject)
	var refused *jigd.Error
	if errors.As(err, &refused) {
		return false, nil // un jig sin ventanas de congelación
	} else if err != nil {
		return false, err
	}
	at := now.UnixMilli()
	return slices.ContainsFunc(windows, func(w jigd.JigFreeze) bool {
		if w.FromMs > at || w.UntilMs != 0 && w.UntilMs <= at {
			return false
		}
		if w.Trunk != "" {
			return w.Trunk == principal
		}
		return !slices.ContainsFunc(w.Except, func(pattern string) bool { ok, _ := path.Match(pattern, principal); return ok })
	}), nil
}

// files pone al día los choques recordados con el diario de jig y devuelve las rachas: choques posteriores al último cambio
// que entró en ese archivo.
func (s *Service) files(ctx context.Context, project string, repeat int, st *watch, now time.Time) ([]FileStreak, error) {
	if err := s.readConflicts(ctx, project, st); err != nil {
		return nil, err
	}
	forget(st.conflicts, now.Add(-conflictWindow).UnixMilli())
	var out []FileStreak
	for _, file := range slices.Sorted(maps.Keys(st.conflicts)) {
		marks := st.conflicts[file]
		if len(marks) < repeat {
			continue
		}
		log, err := s.JD.LogFiltered(ctx, project, file, "", "", 5)
		if err != nil {
			return nil, err
		}
		for _, r := range log.Records {
			if r.Kind.Type == "revert" {
				continue
			}
			marks = slices.DeleteFunc(marks, func(m mark) bool { return m.Ms <= r.TimeUnixMs })
			break
		}
		if len(marks) == 0 {
			delete(st.conflicts, file)
			continue
		}
		st.conflicts[file] = marks
		if len(marks) < repeat {
			continue
		}
		streak := FileStreak{Path: file, Count: len(marks), Since: time.UnixMilli(marks[0].Ms)}
		for _, m := range marks {
			streak.Agents = addName(streak.Agents, m.Agent)
		}
		out = append(out, streak)
	}
	return out, nil
}

// readConflicts lee del diario lo que no se había leído.
func (s *Service) readConflicts(ctx context.Context, project string, st *watch) error {
	for restarted := false; ; restarted = true {
		if st.cursor == 0 {
			head, err := s.JD.Events(ctx, project, -1, 0)
			if err != nil {
				return err
			}
			if head.Cursor == 0 {
				return nil
			}
			st.cursor = max(head.Cursor-firstEvents, 0)
		}
		err := s.readPages(ctx, project, st)
		if !jigd.IsGone(err) || restarted {
			return err
		}
		// Lo que seguía ya no se conserva: se empieza de nuevo, sin contar dos veces.
		st.cursor, st.conflicts = 0, map[string][]mark{}
	}
}

func (s *Service) readPages(ctx context.Context, project string, st *watch) error {
	for range eventPages {
		res, err := s.JD.EventsAfter(ctx, project, st.cursor, 1000)
		if err != nil {
			return err
		}
		for _, e := range res.Events {
			if e.Type != "conflict" {
				continue
			}
			for _, file := range conflictPaths(e.Paths) {
				marks := append(st.conflicts[file], mark{Ms: e.TimeUnixMs, Agent: e.Agent})
				st.conflicts[file] = marks[max(len(marks)-maxMarks, 0):]
			}
		}
		if res.Cursor <= st.cursor {
			return nil
		}
		st.cursor = res.Cursor
		if !res.More {
			return nil
		}
	}
	return nil // lo que falta, en la pasada siguiente
}

// conflictPaths son las rutas de un evento `conflict`.
func conflictPaths(raw json.RawMessage) []string {
	var plain []string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var detailed []struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(raw, &detailed) != nil {
		return nil
	}
	out := make([]string, 0, len(detailed))
	for _, d := range detailed {
		if d.Path != "" {
			out = append(out, d.Path)
		}
	}
	return out
}

// forget quita los choques viejos y, si aún sobran archivos, los que llevan más sin chocar.
func forget(conflicts map[string][]mark, before int64) {
	for file, marks := range conflicts {
		marks = slices.DeleteFunc(marks, func(m mark) bool { return m.Ms < before })
		if len(marks) == 0 {
			delete(conflicts, file)
			continue
		}
		conflicts[file] = marks
	}
	if len(conflicts) <= maxPaths {
		return
	}
	last := func(file string) int64 { m := conflicts[file]; return m[len(m)-1].Ms }
	files := slices.SortedFunc(maps.Keys(conflicts), func(a, b string) int { return cmp.Compare(last(b), last(a)) })
	for _, file := range files[maxPaths:] {
		delete(conflicts, file)
	}
}

// apply deja los episodios como dicen los hallazgos: abre y avisa, pone al día y cierra.
func (s *Service) apply(ctx context.Context, p store.Project, open []store.StallAlert, found []Finding, unknown map[string]bool, now time.Time) error {
	type key struct{ kind, subject string }
	left := map[key]store.StallAlert{}
	for _, a := range open {
		left[key{a.Kind, a.Subject}] = a
	}
	var failed []error
	for _, f := range found {
		k := key{f.Kind, f.Subject}
		if a, ok := left[k]; ok {
			delete(left, k)
			if a.Title != f.Title || a.Detail != f.Detail {
				if err := s.Q.StallAlertUpdate(ctx, store.StallAlertUpdateParams{ID: a.ID, Title: f.Title, Detail: f.Detail}); err != nil {
					failed = append(failed, err)
				}
			}
			continue
		}
		a, err := s.Q.StallAlertOpen(ctx, store.StallAlertOpenParams{ProjectID: p.ID, Kind: f.Kind, Subject: f.Subject, Title: f.Title,
			Detail: f.Detail, Path: f.Path, Quiet: f.Quiet, SinceAt: stamp(f.Since)})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // otra pasada lo acaba de abrir
		} else if err != nil {
			failed = append(failed, err)
			continue
		}
		if a.Quiet {
			continue
		}
		if err := s.publish(ctx, p, a, f.Agents, false); err != nil {
			failed = append(failed, err, s.Q.StallAlertDrop(ctx, a.ID))
		}
	}
	for _, a := range left {
		if unknown[a.Kind] {
			continue
		}
		if !a.Quiet {
			if err := s.publish(ctx, p, a, nil, true); err != nil {
				failed = append(failed, err)
				continue // sigue abierta: la pasada siguiente la vuelve a cerrar
			}
		}
		if err := s.Q.StallAlertClose(ctx, store.StallAlertCloseParams{ID: a.ID, ClosedAt: stamp(now)}); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// publish avisa de que un episodio empezó o, con over, de que pasó (cierra el aviso y sale por webhook).
func (s *Service) publish(ctx context.Context, p store.Project, a store.StallAlert, agents []string, over bool) error {
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return err
	}
	id := strconv.FormatInt(a.ID, 10)
	ev := notify.Event{Project: p, OrgSlug: org.Slug, Kind: notify.KindStall, Subject: "atasco:" + id, Title: a.Title, Body: a.Detail,
		Href: "/" + org.Slug + "/" + p.Slug + a.Path, Key: "atasco:" + id,
		Data: map[string]any{"alert": a.Kind, "since": a.SinceAt.Time.UTC().Format(time.RFC3339), "agents": append([]string{}, agents...)}}
	if over {
		ev.Kind, ev.Resolves, ev.Key, ev.Title = notify.KindStallOver, notify.KindStall, "atasco-fin:"+id, "Ya pasó: "+a.Title // idioma: no
	}
	_, err = s.Hub.Publish(ctx, ev)
	return err
}
