package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/filtro"
	"jighub/internal/gitsandbox"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Estados de una importación.
const (
	StAwaitingKey = "awaiting_key" // por ssh: falta pegar la clave pública en el servidor de git
	StQueued      = "queued"
	StCloning     = "cloning"
	StImporting   = "importing"
	StRegistering = "registering"
	StDone        = "done"
	StFailed      = "failed"
	StCanceled    = "canceled"
)

// keyWait es cuánto espera una importación por ssh a que se pegue su clave pública.
const keyWait = 24 * time.Hour

// Live dice si la importación sigue en marcha.
func Live(state string) bool {
	switch state {
	case StQueued, StCloning, StImporting, StRegistering:
		return true
	}
	return false
}

func (s *Service) repoDir(id uuid.UUID) string {
	return jigd.ImportRepoDir(s.WorkDir, id)
}

// logLine es una línea de la bitácora que ve quien mira la importación.
type logLine struct {
	T    time.Time `json:"t"`
	Text string    `json:"x"`
}

func (s *Service) note(ctx context.Context, id uuid.UUID, format string, a ...any) {
	b, _ := json.Marshal([]logLine{{T: s.now().UTC(), Text: motivo.Limpio(fmt.Sprintf(format, a...))}})
	if err := s.Q.AppendImportLog(ctx, store.AppendImportLogParams{ID: id, Line: b}); err != nil {
		slog.Warn("importar: no se pudo anotar en la bitácora", "importación", id, "error", err)
	}
}

// requester es la cuenta por la que va una tarea (nil: nadie) y si puede escribir en jig. Un error es «no pude comprobarlo».
func (s *Service) requester(ctx context.Context, id *uuid.UUID) (authz.Actor, bool, error) {
	var by authz.Actor
	if id != nil {
		u, err := s.Q.GetUser(ctx, *id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			by = authz.Actor{ID: *id}
		case err != nil:
			return by, false, err
		default:
			by = authz.ActorOf(u)
		}
	}
	reach, err := authz.CheckReachJigd(ctx, by)
	return by, reach, err
}

// Run hace (o continúa) una importación. Cada paso queda anotado en la base, así que tras un reinicio o un reintento sigue donde se quedó:
// un clon completo no se vuelve a bajar y un proyecto que jigd ya creó no se vuelve a importar. Devuelve nil si terminó (bien o con un fallo
// que no se arregla reintentando); un error si conviene reintentar. `final` es el último intento que concede la cola.
func (s *Service) Run(ctx context.Context, id uuid.UUID, final bool) error {
	imp, err := s.Q.GetImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !Live(imp.State) {
		return nil
	}
	if s.GitImportOff { // lo que quedó en la cola se cierra; se puede reanudar cuando se abra
		s.finishFail(ctx, imp, &Failure{Code: CodeGit, Permanent: true, Msg: GitImportSoon})
		return nil
	}
	if imp.CancelRequested {
		s.finishFail(ctx, imp, &Failure{Code: CodeCanceled, Permanent: true, Msg: "Importación cancelada."})
		return nil
	}
	release, ok := takeTurn(s.turnKeys(ctx, imp.OrgID, imp.RequestedBy)...)
	if !ok {
		_ = s.Q.SetImportProgress(ctx, store.SetImportProgressParams{ID: id, Detail: "En espera: ya hay otra importación o espejo en marcha de tu cuenta o de la organización.", Progress: imp.Progress})
		return ErrPersonBusy
	}
	defer release()
	// Mientras se borra de jig lo del intento anterior no se vuelve a escribir ni a registrar.
	if undoing, err := s.Q.ImportWriteUndoing(ctx, id); err != nil {
		return err
	} else if undoing {
		return fmt.Errorf("%w: se está deshaciendo el intento anterior", ErrPersonBusy)
	}
	// Se mira al salir, por el camino que sea: lo que haya quedado escrito en jig de una importación que acabó mal se deshace.
	defer s.settle(context.WithoutCancel(ctx), id)
	if authz.DiskFull() {
		_ = s.Q.SetImportProgress(ctx, store.SetImportProgressParams{ID: id, Detail: "En espera: el servidor tiene el disco casi lleno.", Progress: imp.Progress})
		return authz.ErrDiskFull // la cola la pospone
	}
	// Lo que escribe en jig va por quien pidió importar (authz.MayReachJigd).
	by, reach, err := s.requester(ctx, imp.RequestedBy)
	if err != nil {
		if !final {
			return err // no pude comprobarlo: la cola lo reintenta
		}
		s.finishFail(ctx, imp, &Failure{Code: CodeJigd, Msg: "No se pudo comprobar tu permiso. Reanúdala en un momento."})
		return nil
	}
	if !reach {
		s.finishFail(ctx, imp, &Failure{Code: CodeJigd, Permanent: true, Msg: CreationClosedMessage})
		return nil
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return by })
	// Entre pedirla y correrla (cola, reinicio, reintento o botón) se puede perder el permiso: se mira antes de tocar nada. Quien
	// lo pierde con la importación ya en marcha recibe el proyecto privado y sin dueño (work).
	if !imp.JigdDoneAt.Valid { // con el proyecto ya en jig no se deja huérfano: se registra (work)
		err = s.Authz.Recheck(ctx, imp.RequestedBy, authz.OrgProjectCreate, authz.OrgRes(imp.OrgID))
	}
	if errors.Is(err, authz.ErrRevoked) {
		s.finishFail(ctx, imp, &Failure{Code: CodeJigd, Permanent: true, Msg: err.Error()})
		return nil
	}
	if err != nil {
		if !final {
			return err
		}
		s.finishFail(ctx, imp, &Failure{Code: CodeJigd, Msg: "No se pudo comprobar tu permiso. Reanúdala en un momento."})
		return nil
	}
	err = s.work(ctx, imp)
	if err == nil {
		return nil
	}
	// El servidor se está apagando: la cola lo reintenta al volver, venga el fallo como venga (lo que jig o git contestan a una
	// petición cortada también llega como Failure, y darlo aquí por terminado dejaba la importación en «importando» sin salida).
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	var f *Failure
	if !errors.As(err, &f) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f = &Failure{Code: CodeGit, Msg: motivo.De(err, "Algo falló en el servidor. Reanúdala para probar otra vez.")}
	}
	if f.Permanent || final {
		s.finishFail(context.WithoutCancel(ctx), imp, f)
		return nil
	}
	s.holdClone(ctx, imp)
	why := motivo.Limpio(f.Msg)
	s.note(ctx, id, "Falló un intento: %s", why)
	if cur, gerr := s.Q.GetImport(ctx, id); gerr == nil {
		_ = s.Q.SetImportProgress(ctx, store.SetImportProgressParams{ID: id, Detail: "Reintentando en un momento: " + why, Progress: cur.Progress})
	}
	return err
}

func (s *Service) finishFail(ctx context.Context, imp store.ProjectImport, f *Failure) {
	state, act := StFailed, ActImportFailed
	if f.Code == CodeCanceled {
		state, act = StCanceled, ActImportCanceled
	}
	why := motivo.Limpio(f.Msg)
	done, err := s.Q.FinishImport(ctx, store.FinishImportParams{ID: imp.ID, State: state, Detail: why, ErrorCode: f.Code, Error: why})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("importar: no se pudo cerrar", "importación", imp.ID, "error", err)
		}
		return
	}
	s.note(ctx, imp.ID, "%s", why)
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &done.OrgID, Action: act, ResourceKind: "import", ResourceID: imp.ID.String(), Result: audit.Failed,
		Detail: map[string]any{"código": f.Code}})
	// El clon se conserva un día, para reanudar sin volver a bajarlo, si cabe en el espacio del dueño; lo que la persona canceló o
	// el repositorio que no sirve se borra ya (con nombres que chocan, reanudar tiene que volver a bajarlo ya corregido).
	// Salvo que jig pueda tener algo sin identificar: para demostrar que es de esta importación hace falta el clon.
	if (f.Code == CodeCanceled || f.Code == CodeTooBig || f.Code == CodeEmpty || f.Code == CodeNames) && !s.unproven(ctx, imp.ID) {
		s.dropClone(ctx, imp.ID)
	} else {
		s.holdClone(ctx, imp)
	}
}

func (s *Service) work(ctx context.Context, imp store.ProjectImport) error {
	id := imp.ID
	dir := s.repoDir(id)
	first := true
	step := func(state, detail string, pct int) error {
		d := int32(0)
		if first {
			d, first = 1, false
		}
		_, err := s.Q.SetImportState(ctx, store.SetImportStateParams{ID: id, State: state, Detail: detail, Progress: int32(pct), Attempts: d})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Failure{Code: CodeCanceled, Permanent: true, Msg: "La importación ya había terminado."}
		}
		return err
	}

	// La plaza del cupo diario se gasta antes de clonar, una vez por importación: un clon que falla también cuenta, y los
	// reintentos no gastan otra.
	if !imp.JigdDoneAt.Valid {
		if err := s.Daily.Spend(ctx, byWhom(imp.RequestedBy), id); err != nil {
			if accounts.KindOf(err) == accounts.KindRate {
				return &Failure{Code: CodeQuota, Permanent: true, Msg: "No se importó nada. " + err.Error()}
			}
			return err
		}
	}

	// 1. clonar
	if !CloneDone(dir) {
		if err := step(StCloning, "Conectando con el servidor de git", 1); err != nil {
			return err
		}
		token := ""
		if imp.TokenSealed != nil {
			t, err := s.open(id, imp.TokenSealed)
			if err != nil {
				return &Failure{Code: CodeAuth, Permanent: true, Msg: "No se pudo leer el token guardado. Pega uno nuevo y reanuda."}
			}
			token = t
		}
		u, err := s.Policy.CheckGit(ctx, imp.SourceUrl)
		if err != nil {
			return &Failure{Code: CodeNetwork, Permanent: true, Msg: motivo.De(err, "No se pudo comprobar la dirección del repositorio.")}
		}
		var key *sshSession
		var sshEnv []string
		if u.Scheme == "ssh" {
			if imp.SshKeySealed == nil {
				return &Failure{Code: CodeAuth, Permanent: true, Msg: "La llave de esta importación ya no está. Empieza una nueva."}
			}
			if key, err = s.openSSH(ctx, u, id, imp.SshKeySealed); err != nil {
				return err
			}
			defer key.Close()
			sshEnv = key.env
		}
		s.note(ctx, id, "Clonando %s", Remote(u))
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go s.watchCancel(cctx, id, cancel)
		var last time.Time
		lastPct := -1
		limit, err := s.cloneRoom(ctx, imp.OrgID, id)
		if err != nil {
			return err
		}
		if s.Space != nil {
			defer func() { _ = s.Space.Unhold(context.WithoutCancel(ctx), id) }()
		}
		err = Clone(cctx, CloneOpts{URL: u, Dir: dir, Branch: imp.Branch, Token: token, SSHEnv: sshEnv, AllowHTTP: s.Policy.AllowHTTP, AllowPrivate: s.Policy.AllowPrivate, MaxBytes: limit,
			Progress: func(pct int, detail string) {
				if pct == lastPct || time.Since(last) < 700*time.Millisecond {
					return
				}
				last, lastPct = time.Now(), pct
				_ = s.Q.SetImportProgress(context.WithoutCancel(ctx), store.SetImportProgressParams{ID: id, Detail: detail, Progress: int32(pct)})
			}})
		key.Close() // la llave no sigue en disco mientras jig escribe
		if err != nil {
			var f *Failure
			if errors.As(err, &f) && f.Code == CodeCanceled && ctx.Err() != nil {
				return ctx.Err()
			}
			// Se cortó por el hueco del dueño, no por el tope de la instalación: se dice así.
			if errors.As(err, &f) && f.Code == CodeTooBig && limit != s.MaxRepoBytes {
				return &Failure{Code: CodeQuota, Permanent: true, Msg: noRoomForClone}
			}
			if token != "" {
				err = redactFailure(err, token)
			}
			return err
		}
		s.note(ctx, id, "Clon completo")
	}
	if err := s.Q.ClearImportToken(ctx, id); err != nil { // el token ya no hace falta
		return err
	}

	// 2. mirar lo que trajo y medir lo que jig va a guardar. Aquí se descubre un árbol o un archivo hechos para agotar la
	// memoria, antes de que jig los vea.
	an, err := Analyze(ctx, dir, imp.Branch, true, imp.History)
	if err != nil {
		var f *Failure
		if errors.As(err, &f) || ctx.Err() != nil {
			return err
		}
		return &Failure{Code: CodeGit, Msg: motivo.De(err, "No se pudo mirar el repositorio. Reanúdala para probar otra vez.")}
	}
	info, need := an.Info, an.Bytes
	if err := s.Q.SetImportCommits(ctx, store.SetImportCommitsParams{ID: id, CommitsTotal: ptr(int32(info.Commits)), DefaultBranch: info.Branch, DetectedLang: string(info.Lang)}); err != nil {
		return err
	}
	if err := s.saveAuthors(ctx, id, info.Authors); err != nil {
		return err
	}
	s.note(ctx, id, "Rama «%s»: %d confirmaciones, %d autores", info.Branch, info.Commits, len(info.Authors))
	history, err := s.readHistory(ctx, imp, dir, info.Branch)
	if err != nil {
		return err
	}

	// 3. que jig escriba el proyecto
	if !imp.JigdDoneAt.Valid {
		if err := s.stopIfCanceled(ctx, id); err != nil {
			return err
		}
		// Mientras jig no tenga el proyecto no hay tope que ponerle: se calcula lo que va a guardar y se le aparta al dueño antes de
		// pedírselo, para que dos importaciones a la vez no se queden con el mismo hueco.
		if s.Space != nil {
			if err := s.Space.Hold(ctx, imp.OrgID, id, need); err != nil {
				var full *quota.Exceeded
				if !errors.As(err, &full) {
					return err
				}
				accounts.QuotaRejected(ctx, s.Q, accounts.AsQuotaError(full), audit.Event{ActorKind: "system"})
				why := s.Space.Explain(ctx, imp.OrgID, byWhom(imp.RequestedBy), need)
				if why == "" {
					why = full.Error()
				}
				return &Failure{Code: CodeQuota, Permanent: true, Msg: "No se importó nada: el repositorio, con su historia, ocupa al entrar unos " + quota.Size(need) + ". " + why}
			}
			// Se suelta al registrar el proyecto (desde entonces se mide) o al acabar este intento.
			defer func() { _ = s.Space.Unhold(context.WithoutCancel(ctx), id) }()
		}
		detail := fmt.Sprintf("jig escribe %d confirmaciones como @1…@%d", info.Commits, info.Commits)
		if !imp.History {
			detail = "jig escribe el árbol de la punta como @1"
		}
		if err := step(StImporting, detail, 90); err != nil {
			return err
		}
		if err := gitsandbox.CheckRepo(dir); err != nil { // jigd ve otras carpetas: se revisa lo que se le entrega
			return &Failure{Code: CodeGit, Permanent: true, Msg: "No se importó: " + motivo.De(err, "no se pudo revisar el repositorio traído.")}
		}
		// Se apunta antes de pedírselo: si desde aquí algo falla o el proceso muere, queda escrito qué hay que deshacer.
		wrote, fresh, err := s.noteWrite(ctx, imp, dir, info.Branch)
		if err != nil {
			return err
		}
		stop := s.watchImport(ctx, id, imp.JigdProject)
		ictx := jigd.WithRequestID(jigd.WithImport(ctx, id), writeRequest(wrote))
		res, err := s.JD.GitImport(ictx, imp.JigdProject, dir, info.Branch, imp.History)
		if err != nil && jigd.IsBusy(err) { // jig sigue escribiendo lo que pidió un intento anterior: se espera a que acabe
			err = s.awaitImport(ctx, imp.JigdProject, err)
			if err == nil { // terminó: con el mismo id, jig repite su respuesta si lo escribió este pedido
				res, err = s.JD.GitImport(ictx, imp.JigdProject, dir, info.Branch, imp.History)
			}
		}
		stop()
		if err != nil {
			if !jigd.IsConflict(err) {
				s.forgetRefused(ctx, imp, err)
				return jigdFailure(err)
			}
			tip, mine, oerr := s.ours(ctx, imp, dir, info.Branch)
			switch {
			case oerr != nil:
				slog.Warn("importar: no se pudo comprobar de quién es el proyecto de jig", "importación", id, "error", oerr)
				return &Failure{Code: CodeJigd, Msg: "No se pudo comprobar si el proyecto es el de esta importación. Inténtalo de nuevo en un momento."}
			case mine:
				s.note(ctx, id, "jig ya tenía el proyecto de un intento anterior; se continúa")
				s.noteMade(ctx, imp, tip)
			default:
				if fresh { // era la primera petición y no escribió nada: el nombre es de otro
					if err := s.Q.DropImportWrite(ctx, id); err != nil {
						return err
					}
				}
				return &Failure{Code: CodeJigd, Permanent: true, Msg: "No se importó: " + jigNameConflict(imp.JigdProject).Error()}
			}
		} else {
			s.noteMade(ctx, imp, max(res.Tx, 1))
			s.note(ctx, id, "jig escribió %d confirmaciones (@%d) en %d ms", res.Commits, res.Tx, res.Ms)
			if res.ManifestMismatch > 0 {
				s.note(ctx, id, "%d confirmaciones traían manifiestos de jig que no coinciden (git no guarda carpetas vacías ni permisos finos)", res.ManifestMismatch)
			}
			if note := filtro.Excluded(res.Excluded, res.ExcludedCount); note != "" {
				s.note(ctx, id, "%s", note)
			}
			if len(res.SubmodulesSkiped) > 0 {
				s.note(ctx, id, "Submódulos omitidos: %d (jig no los importa)", len(res.SubmodulesSkiped))
			}
			_ = s.Q.SetImportCommits(ctx, store.SetImportCommitsParams{ID: id, CommitsImported: ptr(int32(res.Commits))})
		}
		if err := s.Q.SetImportJigdDone(ctx, id); err != nil {
			return err
		}
	}

	// 4. registrar en jighub
	if err := step(StRegistering, "Registrando el proyecto en jighub", 97); err != nil {
		return err
	}
	commits, err := s.sourceCommits(ctx, imp, history)
	if err != nil {
		return err
	}
	return s.registerImported(ctx, imp, dir, commits)
}

// importPoll es cada cuánto se pregunta a jig cómo va un `git_import`.
const importPoll = 2 * time.Second

// watchImport cuenta en la pantalla cuántas confirmaciones lleva escritas jig (`import_status`) mientras `git_import` bloquea. La
// función que devuelve lo para y espera a que deje de escribir.
func (s *Service) watchImport(ctx context.Context, id uuid.UUID, project string) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(importPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			st, err := s.JD.ImportStatus(ctx, project)
			if err != nil || st.State != "importing" || st.Total <= 0 {
				continue
			}
			_, err = s.Q.SetImportState(ctx, store.SetImportStateParams{ID: id, State: StImporting,
				Detail: fmt.Sprintf("jig lleva escritas %d de %d confirmaciones", st.Done, st.Total), Progress: int32(90 + 6*min(st.Done, st.Total)/st.Total)})
			if err != nil && ctx.Err() == nil {
				slog.Warn("importar: no se pudo anotar el avance", "importación", id, "error", err)
			}
		}
	}()
	return func() { cancel(); <-done }
}

// awaitImport espera al `git_import` que ya está en marcha. Devuelve nil si terminó bien, su error si falló, y `busy` si jig no sabe
// decir cómo va.
func (s *Service) awaitImport(ctx context.Context, project string, busy error) error {
	for {
		st, err := s.JD.ImportStatus(ctx, project)
		switch {
		case err != nil:
			return err
		case st.State == "done":
			return nil
		case st.State == "failed" && st.Error != nil:
			return &jigd.Error{Op: "git_import", Code: st.Error.Code, Message: st.Error.Message}
		case st.State != "importing":
			return busy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(importPoll):
		}
	}
}

// ours dice si el proyecto de jig con ese nombre es el que esta importación dejó escrito y jig no supo repetir por `id` (con
// historia de varias confirmaciones no puede): nació después de pedirla y su punta es la confirmación de la punta del clon (la de
// origen: con fusiones jig aplana y la del espejo es otra), así
// que quien la pidió no ve nada que no tuviera ya. Haber nacido después no basta: cualquiera puede haber creado ese nombre
// mientras la importación esperaba. Con la duda, no es suyo. Un error es «no pude comprobarlo». tip es la punta comprobada.
func (s *Service) ours(ctx context.Context, imp store.ProjectImport, dir, branch string) (tip uint64, mine bool, err error) {
	if !imp.History { // un solo @1: ahí jig sí repite su respuesta
		return 0, false, nil
	}
	info, err := s.JD.ProjectInfo(ctx, imp.JigdProject)
	if err != nil {
		return 0, false, err
	}
	if info.CreatedUnixMs < imp.CreatedAt.Time.Add(-2*time.Second).UnixMilli() {
		return 0, false, nil
	}
	head, err := gitRun(ctx, dir, nil, "", "log", "-1", "--format=%H", branch, "--")
	if err != nil {
		return 0, false, err
	}
	last, err := s.JD.Log(ctx, imp.JigdProject, info.Tip, info.Tip, 1)
	if err != nil {
		return 0, false, err
	}
	if len(last.Records) != 1 {
		return 0, false, nil
	}
	from := last.Records[0].OriginCommit
	if from == nil { // un jig que no lo guarda
		from = last.Records[0].GitCommit
	}
	if from == nil || *from != strings.TrimSpace(head) {
		return 0, false, nil
	}
	return info.Tip, true, nil
}

func (s *Service) stopIfCanceled(ctx context.Context, id uuid.UUID) error {
	cur, err := s.Q.GetImport(ctx, id)
	if err == nil && cur.CancelRequested {
		return &Failure{Code: CodeCanceled, Permanent: true, Msg: "Importación cancelada."}
	}
	return err
}

// watchCancel mira cada pocos segundos si alguien pidió cancelar y, de ser así, detiene el clon.
func (s *Service) watchCancel(ctx context.Context, id uuid.UUID, cancel context.CancelFunc) {
	t := time.NewTicker(1500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if cur, err := s.Q.GetImport(ctx, id); err == nil && cur.CancelRequested {
				cancel()
				return
			}
		}
	}
}

func redactFailure(err error, token string) error {
	var f *Failure
	if errors.As(err, &f) {
		c := *f
		c.Msg = Redact(c.Msg, token)
		return &c
	}
	if clean := Redact(err.Error(), token); clean != err.Error() {
		return errors.New(clean)
	}
	return err // con su tipo: motivo.De distingue por él lo que no se enseña
}

func ptr[T any](v T) *T { return &v }

func (s *Service) saveAuthors(ctx context.Context, id uuid.UUID, authors []Author) error {
	return s.tx(ctx, nil, func(q *store.Queries) error {
		if err := q.ReplaceImportAuthors(ctx, id); err != nil {
			return err
		}
		for _, a := range authors {
			if err := q.AddImportAuthor(ctx, store.AddImportAuthorParams{ImportID: id, Email: a.Email, Name: a.Name, Commits: int32(a.Commits),
				FirstAt: pgtype.Timestamptz{Time: a.First, Valid: true}, LastAt: pgtype.Timestamptz{Time: a.Last, Valid: true}}); err != nil {
				return err
			}
		}
		return nil
	})
}

// registerImported da de alta el proyecto en jighub: quien pidió la importación queda como su dueño.
func (s *Service) registerImported(ctx context.Context, imp store.ProjectImport, dir string, commits []sourceCommit) error {
	var p store.Project
	// Quién la pidió y si aún puede crear aquí se mira antes de la transacción: authz pide su propia conexión al pool.
	c := accounts.Caller{}
	if imp.RequestedBy != nil {
		u, err := s.Q.GetUser(rls.WithOrg(ctx, imp.OrgID), *imp.RequestedBy)
		if err == nil {
			c.Actor = authz.ActorOf(u)
		}
	}
	// La importación se pidió hace un rato: si quien la pidió ya no puede crear proyectos aquí (salió, lo suspendieron),
	// lo importado queda privado y sin dueño propio.
	vis, owner := imp.Visibility, imp.RequestedBy
	if !s.Authz.Can(rls.WithOrg(ctx, imp.OrgID), c.Actor, authz.OrgProjectCreate, authz.OrgRes(imp.OrgID)) {
		vis, owner = authz.VisPrivate, nil
	}
	forbidden := false
	err := s.tx(ctx, &imp.OrgID, func(q *store.Queries) error {
		org, err := q.GetOrg(ctx, imp.OrgID)
		if err != nil {
			return err
		}
		// La organización pudo dejar de admitir proyectos públicos mientras se importaba: entra privado, que no publica nada.
		if vis == authz.VisPublic && accounts.CheckOrgAllows(org, vis) != nil {
			vis, forbidden = authz.VisPrivate, true
		}
		p, err = s.register(ctx, q, c, org, imp.Slug, imp.Name, imp.Description, imp.JigdProject, vis, owner,
			map[string]any{"visibilidad": vis, "origen": "git", "importación": imp.ID.String(), "historia": imp.History})
		if err != nil {
			return err
		}
		// En la misma transacción que el fin: quien espera la importación (una migración) ya encuentra la correspondencia.
		if err := saveSourceCommits(ctx, q, p.ID, commits); err != nil {
			return err
		}
		if imp.SshKeySealed != nil { // la llave pasa a ser del proyecto: la usa su espejo
			key, err := s.open(keyAAD(imp.ID), imp.SshKeySealed)
			if err != nil {
				return err
			}
			sealed, err := s.seal(keyAAD(p.ID), key)
			if err != nil {
				return err
			}
			if err := q.ReplaceDeployKey(ctx, store.ReplaceDeployKeyParams{ProjectID: p.ID, OrgID: p.OrgID, PublicKey: imp.SshPublicKey, KeySealed: sealed}); err != nil {
				return err
			}
		}
		if _, err := q.FinishImport(ctx, store.FinishImportParams{ID: imp.ID, State: StDone, Detail: "Proyecto listo", ProjectID: &p.ID}); err != nil {
			return err
		}
		// Ya es un proyecto: lo escrito en jig deja de estar pendiente en la misma transacción.
		if err := q.DropImportWrite(ctx, imp.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &imp.OrgID, Action: ActImportFinished, ResourceKind: "project", ResourceID: org.Slug + "/" + p.Slug, Detail: map[string]any{"importación": imp.ID.String()}}.By(c.Actor))
	})
	if err != nil {
		var uf interface{ Error() string }
		if errors.As(err, &uf) && isConflictErr(err) {
			return &Failure{Code: CodeName, Permanent: true, Msg: "El proyecto quedó escrito en jig pero ya hay otro con ese nombre en jighub: " + motivo.De(err, "elige otro nombre.")}
		}
		if accounts.KindOf(err) == accounts.KindQuota {
			accounts.QuotaRejected(ctx, s.Q, err, audit.Event{ActorKind: "system"})
			return &Failure{Code: CodeQuota, Permanent: true, Msg: motivo.De(err, "El plan de la organización no admite otro proyecto.")}
		}
		return err
	}
	if forbidden {
		s.note(ctx, imp.ID, "La organización ya no admite proyectos públicos: quedó privado")
	}
	s.note(ctx, imp.ID, "Proyecto registrado")
	s.dropClone(ctx, imp.ID) // ya es un proyecto: se mide, no se aparta
	s.registered(ctx, p)
	return nil
}

func isConflictErr(err error) bool { return accounts.KindOf(err) == accounts.KindConflict }

// byWhom es la cuenta que pidió la importación (uuid.Nil: ya no existe).
func byWhom(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
