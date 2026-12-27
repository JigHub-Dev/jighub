package tasks

// El buzón de una ejecución: lo que la máquina que tiene el trabajo pide (secretos) y entrega (registro). Quien lo sirve por HTTP
// (web) comprueba antes el token del trabajo (CheckToken) y la prueba DPoP, y le pasa la huella de la clave demostrada.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// Topes del registro.
const (
	MaxLogChunk  = 64 << 10
	logHead      = 2 << 20 // se guardan el principio…
	logTail      = 2 << 20 // …y el final
	maxLogOffset = 1 << 30
	maxLogChunks = 40000 // un envío por segundo durante el plazo máximo, con holgura
)

var (
	// ErrNotYours: la máquina que pide no es la que tiene este trabajo, o ya no puede.
	ErrNotYours = errors.New("este trabajo no es de esta máquina") // idioma: no (lo recibe la máquina)
	// ErrOver: la ejecución ya terminó o se canceló.
	ErrOver = errors.New("la ejecución ya terminó") // idioma: no (lo recibe la máquina)
	// ErrTaken: los secretos de esta ejecución ya se entregaron.
	ErrTaken = errors.New("los secretos de esta ejecución ya se entregaron") // idioma: no (lo recibe la máquina)
	// ErrRevoked: la ejecución ya no puede recibir secretos (quien la lanzó perdió el permiso o se retiró la aceptación).
	ErrRevoked = errors.New("la ejecución ya no puede recibir secretos") // idioma: no (lo recibe la máquina)
)

// Box es un buzón abierto: la ejecución, su proyecto y la máquina que demostró tener el trabajo.
type Box struct {
	Project store.Project
	Run     store.TaskRun
	Runner  store.Runner
}

// Open comprueba que la máquina con la clave jkt es la que tiene el trabajo de esa ejecución: viva, del proyecto, con su dueña
// todavía administrándolo y la que jig dice. Devuelve además el contexto de la organización, con el que se sigue. A jig se le
// pregunta en cada petición, también con la máquina ya anotada: una revocada allí deja de tener el trabajo al momento.
func (s *Runs) Open(ctx context.Context, id uuid.UUID, jkt string) (context.Context, Box, error) {
	var box Box
	ref, err := s.q.GetTaskRunProject(rls.Maintenance(ctx, "buzón de tareas: solo para saber de qué organización es la ejecución"), id) // idioma: no (registro)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, box, ErrNotYours
	}
	if err != nil {
		return ctx, box, err
	}
	ctx = rls.WithOrg(ctx, ref.OrgID)
	if box.Project, err = s.q.GetProjectByID(ctx, ref.ProjectID); err != nil {
		return ctx, box, err
	}
	p := box.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return ctx, box, ErrNotYours
	}
	// El envío puede adelantarse a que jighub anote el id del trabajo.
	for try := 0; ; try++ {
		if box.Run, err = s.q.GetTaskRun(ctx, id); err != nil {
			return ctx, box, err
		}
		if box.Run.JobID != "" || try == 10 || !Active(box.Run.State) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx, box, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	run := box.Run
	if !Active(run.State) || run.CancelAt.Valid || p.ArchivedAt.Valid {
		return ctx, box, ErrOver
	}
	if run.JobID == "" {
		return ctx, box, ErrNotYours
	}
	st, err := s.Jig.JobStatus(authz.AsSystem(ctx), p.JigdProject, run.JobID)
	if jigd.IsMissing(err) {
		return ctx, box, ErrNotYours
	}
	if err != nil {
		return ctx, box, err
	}
	rid, ok := runnerID(st.Runner)
	if st.State == jigd.JobLost { // si es porque se revocó la máquina, la ejecución vuelve a la cola sin esperar al reloj
		s.settle(ctx, p, run)
	}
	if st.State != jigd.JobClaimed || !ok || run.RunnerID != nil && *run.RunnerID != rid {
		return ctx, box, ErrNotYours
	}
	r, err := s.q.GetRunner(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, box, ErrNotYours
	}
	if err != nil {
		return ctx, box, err
	}
	if r.Jkt != jkt || r.OrgID != p.OrgID {
		return ctx, box, ErrNotYours
	}
	if r.RevokedAt.Valid {
		s.settle(ctx, p, run)
		return ctx, box, ErrNotYours
	}
	// Asignada al proyecto y su dueña lo sigue administrando: lo mismo que decide el alcance de su token.
	scopes, err := s.Runners.Scopes(ctx, r)
	if err != nil {
		slog.DebugContext(ctx, "tareas: la máquina no puede", "runner", r.ID, "error", err)
		return ctx, box, ErrNotYours
	}
	if !slices.Contains(scopes, scope.Project(p.JigdProject, scope.Run)) {
		return ctx, box, ErrNotYours
	}
	box.Runner = r
	if run.State == RunQueued {
		if _, err := s.q.StartTaskRun(ctx, store.StartTaskRunParams{ID: run.ID, RunnerID: &r.ID, RunnerName: r.Name}); err != nil {
			return ctx, box, err
		}
	}
	return ctx, box, nil
}

// TakeSecrets entrega los secretos de la ejecución, una sola vez. El intento se gasta aunque la entrega falle: la máquina no
// corre sin ellos.
func (s *Runs) TakeSecrets(ctx context.Context, box Box, ip string) (map[string]string, error) {
	run, p := box.Run, box.Project
	if len(run.SecretNames) == 0 {
		return map[string]string{}, nil
	}
	n, err := s.q.TakeTaskSecrets(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ErrTaken
	}
	note := func(why string) {
		if err := s.q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: run.ID, Detail: why}); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo anotar por qué no hubo secretos", "ejecución", run.ID, "error", err)
		}
	}
	if why, err := s.revoked(ctx, p, run); err != nil {
		note("No se entregaron los secretos.") // idioma: no (se guarda con la ejecución)
		return nil, err
	} else if why != "" {
		note("No se entregaron los secretos. " + why) // idioma: no (se guarda con la ejecución)
		return nil, ErrRevoked
	}
	defs, err := Load(ctx, s.Jig, p.JigdProject, uint64(run.Tx))
	if err != nil {
		note("No se entregaron los secretos: no se pudo leer la tarea en jig.") // idioma: no (se guarda con la ejecución)
		return nil, err
	}
	d, ok := defs.Find(run.Task)
	if !ok || d.Fingerprint() != run.Fingerprint {
		note("No se entregaron los secretos: la tarea no es la que se pidió.") // idioma: no (se guarda con la ejecución)
		return nil, ErrDefinitionChanged
	}
	del := Delivery{Project: p, Task: d, RunnerID: box.Runner.ID, RunID: run.ID, IP: ip}
	env, err := s.Secrets.For(ctx, del)
	if err != nil {
		var missing *MissingSecretError
		if errors.Is(err, ErrNotAccepted) || errors.Is(err, ErrRunnerNotAllowed) || errors.As(err, &missing) {
			note("No se entregaron los secretos: " + err.Error() + ".") // idioma: no (se guarda con la ejecución)
		} else {
			note("No se entregaron los secretos.") // idioma: no (se guarda con la ejecución)
		}
		return nil, err
	}
	// Se guarda lo que sale antes de que salga, para taparlo aunque el secreto cambie a mitad.
	if err := s.keepDelivered(ctx, run, env, del); err != nil {
		note("No se entregaron los secretos.") // idioma: no (se guarda con la ejecución)
		return nil, err
	}
	return env, nil
}

// AppendLog guarda un trozo del registro, tapado otra vez. El registro solo avanza: un trozo que empieza antes de lo ya
// recibido (repetido o solapado) no entra, y así lo guardado no pasa del principio y el final. stop: la máquina puede dejar de
// enviar. Con el dueño del proyecto sin espacio no se guarda más registro y la ejecución dice por qué.
func (s *Runs) AppendLog(ctx context.Context, box Box, offset int64, data []byte) (stop bool, err error) {
	run := box.Run
	if len(data) == 0 {
		return false, nil
	}
	if offset < 0 || offset > maxLogOffset-int64(len(data)) || len(data) > MaxLogChunk || run.LogChunks >= maxLogChunks || authz.DiskFull() {
		return true, nil
	}
	// La marca que deja el reparto del espacio (internal/espacio): sumar lo del dueño en cada trozo sería caro.
	full, err := s.q.ProjectOwnerFull(ctx, box.Project.ID)
	if err != nil {
		return false, err
	}
	if full {
		if run.Detail != "" {
			return true, nil
		}
		return true, s.q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: run.ID, Detail: logNoRoom})
	}
	masker, err := s.Secrets.Masker(ctx, run)
	if err != nil {
		return false, err
	}
	end := offset + int64(len(data))
	err = s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.AdvanceTaskLog(ctx, store.AdvanceTaskLogParams{ID: run.ID, StartPos: offset, EndPos: end, MaxChunks: maxLogChunks})
		if err != nil || n == 0 {
			return err
		}
		// La máquina envía líneas enteras salvo las muy largas: si lo último guardado no acaba en salto, este trozo sigue esa línea.
		last, err := q.ListTaskLogTail(ctx, store.ListTaskLogTailParams{RunID: run.ID, MaxRows: 1})
		if err != nil {
			return err
		}
		midLine := len(last) == 1 && !bytes.HasSuffix(last[0].Data, []byte("\n"))
		if _, err := q.AddTaskLogChunk(ctx, store.AddTaskLogChunkParams{RunID: run.ID, Pos: offset, Data: masker.MaskChunk(data, midLine)}); err != nil {
			return err
		}
		if end <= logHead+logTail {
			return nil
		}
		cut, err := q.TrimTaskLog(ctx, store.TrimTaskLogParams{RunID: run.ID, HeadEnd: logHead, TailStart: end - logTail})
		if err != nil || cut == 0 {
			return err
		}
		return q.MarkTaskLogTrimmed(ctx, run.ID)
	})
	return false, err
}

// keepDelivered guarda cifrado lo que se entrega y anota la entrega en la auditoría, las dos cosas o ninguna: sin línea de
// auditoría no se entrega.
func (s *Runs) keepDelivered(ctx context.Context, run store.TaskRun, env map[string]string, del Delivery) error {
	plain, err := json.Marshal(env)
	if err != nil {
		return err
	}
	sealed, err := secretbox.Seal(s.Secrets.master, deliveredAAD(run.ID), plain)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.SetTaskRunDelivered(ctx, store.SetTaskRunDeliveredParams{ID: run.ID, Delivered: sealed})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrOver
		}
		return audit.Write(ctx, q, deliveredEvent(del))
	})
}

const omitted = "\n[… se omitió la parte del medio del registro …]\n" // idioma: no (parte del registro, lo reciben programas)

const logNoRoom = "El registro se cortó: el dueño del proyecto no tiene espacio libre." // idioma: no (se guarda con la ejecución)

// LogTail es el final del registro, hasta max bytes, como texto. cut: hay más antes.
func (s *Runs) LogTail(ctx context.Context, run store.TaskRun, max int) (text string, cut bool, err error) {
	rows, err := s.q.ListTaskLogTail(ctx, store.ListTaskLogTailParams{RunID: run.ID, MaxRows: 2000})
	if err != nil {
		return "", false, err
	}
	var parts [][]byte
	size := 0
	for _, r := range rows { // del más nuevo al más viejo
		if size >= max {
			break
		}
		parts = append(parts, r.Data)
		size += len(r.Data)
	}
	cut = len(parts) < len(rows) || len(rows) == 2000
	slices.Reverse(parts)
	var all []byte
	for _, p := range parts {
		all = append(all, p...)
	}
	if len(all) > max {
		all, cut = all[len(all)-max:], true
	}
	return clean(string(all)), cut, nil
}

// WriteLog escribe el registro guardado entero en w.
func (s *Runs) WriteLog(ctx context.Context, run store.TaskRun, w interface{ Write([]byte) (int, error) }) error {
	var from, end int64
	for {
		rows, err := s.q.ListTaskLog(ctx, store.ListTaskLogParams{RunID: run.ID, FromPos: from, MaxRows: 200})
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, r := range rows {
			// El tapado cambia largos: solo es un hueco si de verdad se quitó algo y el salto pasa de un trozo.
			if run.LogTrimmed && r.Pos >= logHead && r.Pos-end > MaxLogChunk {
				if _, err := w.Write([]byte(omitted)); err != nil {
					return err
				}
			}
			if _, err := w.Write(r.Data); err != nil {
				return err
			}
			end = r.Pos + int64(len(r.Data))
			from = r.Pos + 1
		}
	}
}
