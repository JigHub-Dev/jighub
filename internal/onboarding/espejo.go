package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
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
	"jighub/internal/store"
)

// Espejo entrante (docs/ESPEJO-ENTRANTE.md): un proyecto cuyo código sigue viviendo en un repositorio git remoto se mantiene al día en jig
// con `git_push`, sin volver a importar. Aquí están el servicio y el algoritmo; el trabajo de la cola está en internal/jobs/espejo.go.

// Acciones de auditoría del espejo.
const (
	ActMirrorEnabled  = "project.mirror.enabled"
	ActMirrorSynced   = "project.mirror.synced"
	ActMirrorRequest  = "project.mirror.requested"
	ActMirrorPaused   = "project.mirror.paused"
	ActMirrorResumed  = "project.mirror.resumed"
	ActMirrorDisabled = "project.mirror.disabled"
	ActMirrorHook     = "project.mirror.hook_rotated"
)

// PauseSpace: al dueño no le queda sitio para el clon.
const PauseSpace = "espacio"

// Resultados de una corrida.
const (
	RunOK        = "ok"
	RunNothing   = "sin_novedades"
	RunPaused    = "pausado"
	RunFailed    = "fallido"
	MirrorActive = "activo"
	MirrorPaused = "pausado"
)

// Intervalo del espejo: mínimo 5 minutos y máximo una semana; 15 minutos por omisión.
const (
	MinMirrorInterval     = 5 * time.Minute
	MaxMirrorInterval     = 7 * 24 * time.Hour
	DefaultMirrorInterval = 15 * time.Minute
)

// MirrorHeldByReview es lo que se dice de un espejo en un proyecto que exige revisión.
const MirrorHeldByReview = "Este proyecto exige revisión: lo que llega de fuera no entra al tronco y el espejo no puede traer nada. Para que siga, quita la revisión exigida en las reglas y pulsa «Reanudar»; si no, desactiva el espejo."

// MirrorNotHere es lo que se dice donde un espejo no puede funcionar.
const MirrorNotHere = "Los espejos con git todavía no funcionan en esta instalación: el servidor de los proyectos no puede traer cambios de un origen."

// mirrorBatch es cuántas confirmaciones entran en cada `git_push`. Por red el token vive 30 s y un jig posterior a v300 lo vuelve a
// mirar en cada confirmación que escribe: una historia larga va por tandas. Es variable para las pruebas.
var mirrorBatch = 20

// mirrorTimedOut es lo que se anota cuando una corrida agota el plazo que le da la cola.
const mirrorTimedOut = "La sincronización tardó más de lo que puede durar y se detuvo. Se volverá a intentar; si se repite, hay demasiado que traer para un espejo."

// PauseClosed es el motivo de un espejo cuya cuenta todavía no puede hacer llegar código a jig (JIGHUB_PROJECT_CREATION).
const PauseClosed = "cerrado"

// CreationClosedMessage es lo que se anota en lo que se para por esa política.
const CreationClosedMessage = "Crear proyectos y traerles código se abrirá pronto."

// PauseKey es el motivo de un espejo por ssh recién creado: falta pegar la clave pública en el servidor de git.
const PauseKey = "llave"

// PauseLink es el motivo de un espejo cuyo proyecto dejó de estar enlazado con su proyecto de jig (lo pone la base al desligar
// o quedar en duda, y la corrida si lo ve antes). No se reanuda solo.
const PauseLink = "enlace"

// linkMessage es lo que se contesta a quien quiere activar o reanudar un espejo de un proyecto sin enlace.
const linkMessage = "Este proyecto no está enlazado con su proyecto de jig: el espejo no puede escribir en él. Mira el enlace con jig del proyecto."

// PauseOwner es el motivo de un espejo cuya cuenta ya no administra el proyecto. Quien lo reanude responde por él.
const (
	PauseOwner       = "sin_permiso"
	ownerGoneMessage = "Quien activó este espejo ya no administra el proyecto. Revisa el origen y reanúdalo para que siga."
)

// MirrorRequest es lo que pide el formulario «Espejo».
type MirrorRequest struct {
	Project  store.Project
	URL      string
	Branch   string
	Token    string
	Interval time.Duration // 0: el de por omisión
}

func (s *Service) mirrorGuard(ctx context.Context, c accounts.Caller, p store.Project, withToken bool) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": string(authz.ProjectSettings)}}.By(c.Actor))
		return forbidden("El espejo es de mantenedores del proyecto.")
	}
	if withToken && !s.Authz.Can(ctx, c.Actor, authz.ProjectVisibility, authz.ProjectRes(p)) {
		return forbidden("Guardar una credencial de acceso (token o llave) lo decide el dueño del proyecto.")
	}
	return nil
}

func cleanInterval(d time.Duration) (time.Duration, error) {
	if d == 0 {
		return DefaultMirrorInterval, nil
	}
	if d < MinMirrorInterval || d > MaxMirrorInterval {
		return 0, invalid("El intervalo va de 5 minutos a 7 días.")
	}
	return d, nil
}

func (s *Service) mirrorAudit(ctx context.Context, q store.Querier, c *accounts.Caller, p store.Project, act string, detail map[string]any) error {
	ev := audit.Event{OrgID: &p.OrgID, Action: act, ResourceKind: "project", ResourceID: p.Slug, Detail: detail}
	if c != nil {
		ev.IP = c.IP
		ev = ev.By(c.Actor)
	}
	return audit.Write(ctx, q, ev)
}

// MirrorOf devuelve el espejo del proyecto, si lo tiene.
func (s *Service) MirrorOf(ctx context.Context, projectID uuid.UUID) (store.ProjectMirror, bool, error) {
	m, err := s.Q.GetMirrorByProject(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

// MirrorRuns devuelve las últimas corridas del espejo.
func (s *Service) MirrorRuns(ctx context.Context, id uuid.UUID, n int32) ([]store.ProjectMirrorRun, error) {
	return s.Q.ListMirrorRuns(ctx, store.ListMirrorRunsParams{MirrorID: id, Limit: n})
}

// PausedMirror devuelve el espejo del proyecto solo si está pausado (para el aviso de la portada).
func (s *Service) PausedMirror(ctx context.Context, projectID uuid.UUID) (store.ProjectMirror, bool) {
	m, err := s.Q.GetPausedMirrorByProject(ctx, projectID)
	return m, err == nil
}

// EnableMirror activa el espejo del proyecto y pide la primera sincronización. No toca git ni escribe en jigd: eso lo hace el trabajo. Por ssh usa
// la llave del proyecto; si todavía no tenía, la genera y el espejo nace pausado hasta que se pegue la clave pública y se reanude.
func (s *Service) EnableMirror(ctx context.Context, c accounts.Caller, in MirrorRequest) (store.ProjectMirror, error) {
	if err := s.gitMirror(); err != nil {
		return store.ProjectMirror{}, err
	}
	p := in.Project
	token, err := cleanToken(in.Token)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	if err := s.mirrorGuard(ctx, c, p, token != "" || IsSSH(in.URL)); err != nil {
		return store.ProjectMirror{}, err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return store.ProjectMirror{}, conflict(linkMessage)
	}
	u, err := s.Policy.CheckGit(ctx, in.URL)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	bySSH := u.Scheme == "ssh"
	if bySSH && token != "" {
		return store.ProjectMirror{}, invalid("Por ssh no se usa token: jighub entra con la llave del proyecto.")
	}
	if bySSH && !SSHAvailable() {
		return store.ProjectMirror{}, invalid("Este servidor no tiene cliente ssh: usa la dirección https o pide a quien administra jighub que lo instale.")
	}
	branch := strings.TrimSpace(in.Branch)
	if branch == "" || !ValidBranch(branch) {
		return store.ProjectMirror{}, invalid("Escribe el nombre de la rama que se espeja (por ejemplo main).")
	}
	every, err := cleanInterval(in.Interval)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	if s.EnqueueMirror == nil {
		return store.ProjectMirror{}, errors.New("la cola de trabajos no está conectada")
	}
	id := uuid.New()
	var sealed []byte
	if token != "" {
		if sealed, err = s.seal(id, token); err != nil {
			return store.ProjectMirror{}, err
		}
	}
	hook, err := s.newHookSecret(id)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	by := c.Actor.ID
	keep, back, err := s.spendDaily(ctx, by)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	defer back()
	u = s.Policy.withGitSuffix(ctx, u, token, "git-upload-pack")
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return store.ProjectMirror{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", p.OrgID.String()); err != nil {
		return store.ProjectMirror{}, err
	}
	q := store.New(tx)
	newKey := false
	if bySSH {
		if _, err := q.GetDeployKey(ctx, p.ID); errors.Is(err, pgx.ErrNoRows) {
			public, key, err := s.newDeployKey(p.ID, "jighub:"+p.Slug)
			if err != nil {
				return store.ProjectMirror{}, err
			}
			if err := q.CreateDeployKey(ctx, store.CreateDeployKeyParams{ProjectID: p.ID, OrgID: p.OrgID, PublicKey: public, KeySealed: key}); err != nil {
				return store.ProjectMirror{}, err
			}
			newKey = true
		} else if err != nil {
			return store.ProjectMirror{}, err
		}
	}
	m, err := q.CreateMirror(ctx, store.CreateMirrorParams{ID: id, OrgID: p.OrgID, ProjectID: p.ID, Url: Remote(u), Branch: branch, TokenSealed: sealed,
		IntervalSecs: int32(every / time.Second), CreatedBy: &by, HookSealed: hook})
	if isUnique(err) {
		return store.ProjectMirror{}, conflict("Este proyecto ya tiene un espejo. Desactívalo antes de crear otro.")
	}
	if err != nil {
		return store.ProjectMirror{}, err
	}
	if err := s.mirrorAudit(ctx, q, &c, p, ActMirrorEnabled, map[string]any{"origen": Remote(u), "rama": branch, "intervalo_s": int(every / time.Second), "con_token": token != "", "con_llave": bySSH}); err != nil {
		return store.ProjectMirror{}, err
	}
	if newKey {
		if m, err = q.PauseMirror(ctx, store.PauseMirrorParams{ID: m.ID, PauseReason: PauseKey}); err != nil {
			return store.ProjectMirror{}, err
		}
	} else if err := s.EnqueueMirror(ctx, tx, m.ID, true); err != nil {
		return store.ProjectMirror{}, fmt.Errorf("no se pudo poner el espejo en la cola: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return m, err
	}
	keep()
	return m, nil
}

func (s *Service) loadMirror(ctx context.Context, c accounts.Caller, p store.Project, withToken bool) (store.ProjectMirror, error) {
	if err := s.mirrorGuard(ctx, c, p, withToken); err != nil {
		return store.ProjectMirror{}, err
	}
	m, ok, err := s.MirrorOf(ctx, p.ID)
	if err != nil {
		return m, err
	}
	if !ok {
		return m, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Este proyecto no tiene espejo."}
	}
	return m, nil
}

// SyncMirrorNow pide «Traer ahora»: encola una corrida sin esperar al intervalo.
func (s *Service) SyncMirrorNow(ctx context.Context, c accounts.Caller, p store.Project) error {
	if err := s.gitMirror(); err != nil {
		return err
	}
	m, err := s.loadMirror(ctx, c, p, false)
	if err != nil {
		return err
	}
	if m.Status != MirrorActive {
		return conflict("El espejo está pausado: reanúdalo primero.")
	}
	if m.RunningSince.Valid && time.Since(m.RunningSince.Time) < 2*time.Hour {
		return conflict("Ya se está sincronizando. Espera a que termine.")
	}
	if s.EnqueueMirror == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", p.OrgID.String()); err != nil {
		return err
	}
	if err := s.mirrorAudit(ctx, store.New(tx), &c, p, ActMirrorRequest, nil); err != nil {
		return err
	}
	if err := s.EnqueueMirror(ctx, tx, m.ID, true); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PauseMirror detiene las sincronizaciones hasta que alguien lo reanude.
func (s *Service) PauseMirror(ctx context.Context, c accounts.Caller, p store.Project) error {
	m, err := s.loadMirror(ctx, c, p, false)
	if err != nil {
		return err
	}
	if m.Status == MirrorPaused {
		return conflict("El espejo ya está pausado.")
	}
	return s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		if _, err := q.PauseMirror(ctx, store.PauseMirrorParams{ID: m.ID, PauseReason: "manual", Error: ""}); err != nil {
			return err
		}
		return s.mirrorAudit(ctx, q, &c, p, ActMirrorPaused, map[string]any{"motivo": "manual"})
	})
}

// ResumeMirror reanuda un espejo pausado y pide una sincronización enseguida. `token`, si no está vacío, reemplaza al guardado (para un
// token vencido). Se olvida hasta dónde llegó jig: el punto común se busca de nuevo.
func (s *Service) ResumeMirror(ctx context.Context, c accounts.Caller, p store.Project, token string) error {
	if err := s.gitMirror(); err != nil {
		return err
	}
	token, err := cleanToken(token)
	if err != nil {
		return err
	}
	m, err := s.loadMirror(ctx, c, p, token != "")
	if err != nil {
		return err
	}
	if m.Status != MirrorPaused {
		return conflict("El espejo no está pausado.")
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return conflict(linkMessage)
	}
	if token != "" && IsSSH(m.Url) {
		return invalid("Por ssh no se usa token.")
	}
	var sealed []byte
	if token != "" {
		if sealed, err = s.seal(m.ID, token); err != nil {
			return err
		}
	}
	if s.EnqueueMirror == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	keep, back, err := s.spendDaily(ctx, c.Actor.ID)
	if err != nil {
		return err
	}
	defer back()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", p.OrgID.String()); err != nil {
		return err
	}
	q := store.New(tx)
	by := c.Actor.ID
	if _, err := q.ResumeMirror(ctx, store.ResumeMirrorParams{ID: m.ID, TokenSealed: sealed, CreatedBy: &by}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict("El espejo ya no está pausado.")
		}
		return err
	}
	if err := s.mirrorAudit(ctx, q, &c, p, ActMirrorResumed, map[string]any{"token_nuevo": token != ""}); err != nil {
		return err
	}
	if err := s.EnqueueMirror(ctx, tx, m.ID, true); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	keep()
	return nil
}

// DisableMirror quita el espejo (y su clon). Lo que ya entró en jig se queda.
func (s *Service) DisableMirror(ctx context.Context, c accounts.Caller, p store.Project) error {
	m, err := s.loadMirror(ctx, c, p, false)
	if err != nil {
		return err
	}
	err = s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		if err := q.DeleteMirror(ctx, m.ID); err != nil {
			return err
		}
		return s.mirrorAudit(ctx, q, &c, p, ActMirrorDisabled, map[string]any{"origen": m.Url, "rama": m.Branch})
	})
	if err == nil {
		_ = os.RemoveAll(s.mirrorDir(m.ID))
	}
	return err
}

// DueMirrors devuelve los espejos activos a los que les toca sincronizar.
func (s *Service) DueMirrors(ctx context.Context) ([]uuid.UUID, error) {
	if s.GitMirrorOff {
		return nil, nil
	}
	return s.Q.ListDueMirrors(ctx)
}

// ---- la corrida ----

// mirrorOutcome es lo que una corrida logró.
type mirrorOutcome struct {
	Commits        int
	From, To       string // confirmaciones del origen entre las que se movió el espejo
	Upstream, Head string
	Tx             int64
	Pushed         bool // `git_push` falló pero jig avanzó: parte de las confirmaciones entró
}

// tellMirror deja en la bandeja de quien activó el espejo que se rindió: si no, solo consta en la auditoría.
func (s *Service) tellMirror(ctx context.Context, m store.ProjectMirror, title, why string) {
	if m.CreatedBy == nil {
		return
	}
	if _, err := s.Q.InsertNotification(ctx, store.InsertNotificationParams{UserID: *m.CreatedBy, ProjectID: &m.ProjectID, Kind: "espejo-fallido", Urgency: "inmediata",
		Subject: "espejo:" + m.ID.String(), Title: title, Body: why, Href: "/avisos", Detail: []byte("{}")}); err != nil {
		slog.Warn("espejo: no se pudo avisar", "espejo", m.ID, "error", err)
	}
}

// RunMirror hace una sincronización del espejo. Devuelve nil si terminó (bien, o con un fallo que pausa el espejo, o el último intento);
// un error si conviene reintentar. `final` es el último intento que concede la cola; `manual` dice si la pidió una persona.
func (s *Service) RunMirror(ctx context.Context, id uuid.UUID, manual, final bool) error {
	if s.GitMirrorOff { // lo que ya estaba en la cola no hace nada; el espejo queda como estaba
		return nil
	}
	if authz.DiskFull() {
		return nil // le vuelve a tocar en el próximo turno del reloj
	}
	m, err := s.Q.ClaimMirror(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no existe, o ya hay otra corrida
	}
	if err != nil {
		return err
	}
	if m.Status != MirrorActive {
		_ = s.Q.ReleaseMirror(ctx, id)
		return nil
	}
	release, ok := takeTurn(s.turnKeys(ctx, m.OrgID, m.CreatedBy)...)
	if !ok {
		_ = s.Q.ReleaseMirror(ctx, id)
		if manual {
			return ErrPersonBusy // la cola lo pospone
		}
		return nil // le vuelve a tocar en el próximo turno del reloj
	}
	defer release()
	// Lo que escribe en jig va por quien activó el espejo (authz.MayReachJigd).
	// Pausar no se deshace solo: «no pude comprobarlo» suelta el turno y devuelve el error.
	by, reach, err := s.requester(ctx, m.CreatedBy)
	if err != nil {
		_ = s.Q.ReleaseMirror(ctx, id)
		return err
	}
	if !reach {
		_, err := s.Q.PauseMirror(ctx, store.PauseMirrorParams{ID: id, PauseReason: PauseClosed, Error: CreationClosedMessage})
		return err
	}
	// Quien lo activó (o lo reanudó) sigue administrando el proyecto: si no, su repositorio dejaría de ser de fiar.
	project, err := s.Q.GetProjectByID(ctx, m.ProjectID)
	if err != nil {
		_ = s.Q.ReleaseMirror(ctx, id)
		return err
	}
	if project.JigdDoubtMs != nil || project.JigdUnlinkedName != nil { // el espejo escribe en jig por nombre
		return s.Q.ReleaseMirror(ctx, id)
	}
	// La comparación con jig corre cada minuto: antes de escribir se mira que el nombre siga siendo el proyecto de la fila.
	info, err := s.JD.ProjectInfo(ctx, project.JigdProject)
	if err != nil && !jigd.IsNotFound(err) { // sin saber cuál es, no se escribe
		_ = s.Q.ReleaseMirror(ctx, id)
		return err
	}
	if err == nil && !accounts.SameJigPrint(project, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		const msg = "En jig ese nombre es ahora otro proyecto: no se escribió nada en él."
		_, err := s.Q.PauseMirror(ctx, store.PauseMirrorParams{ID: id, PauseReason: PauseLink, Error: msg})
		if err == nil {
			s.tellMirror(ctx, m, "Se pausó el espejo de un proyecto tuyo", msg)
			s.mirrorAuditByID(ctx, m, ActMirrorPaused, map[string]any{"motivo": PauseLink})
		}
		return err
	}
	may, err := s.Authz.Decide(ctx, by, authz.ProjectSettings, authz.ProjectRes(project))
	if err != nil {
		_ = s.Q.ReleaseMirror(ctx, id)
		return err
	}
	if !may.Allowed {
		_, err := s.Q.PauseMirror(ctx, store.PauseMirrorParams{ID: id, PauseReason: PauseOwner, Error: ownerGoneMessage})
		if err == nil {
			s.mirrorAuditByID(ctx, m, ActMirrorPaused, map[string]any{"motivo": PauseOwner})
		}
		return err
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return by })
	trigger := "intervalo"
	if manual {
		trigger = "manual"
	}
	started := s.now()
	out, err := s.syncMirror(ctx, m)
	// Otra historia muy larga tiene el turno: ni fallo ni pausa, se deja para después como con cualquier turno ocupado.
	if errors.Is(err, ErrPersonBusy) {
		_ = s.Q.ReleaseMirror(ctx, id)
		if manual {
			return ErrPersonBusy
		}
		return nil
	}
	// Plazo agotado no es el servidor apagándose (eso cancela): se anota como cualquier fallo, ya sin reintento inmediato, que
	// volvería a gastar el plazo entero, y con un contexto que todavía deja escribir.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		late, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		ctx = late
		if err != nil {
			err, final = &Failure{Code: CodeNetwork, Msg: mirrorTimedOut}, true
		}
	}
	run := store.InsertMirrorRunParams{MirrorID: id, Trigger: trigger, StartedAt: pgtype.Timestamptz{Time: started, Valid: true}, FromSha: out.From, ToSha: out.To, Commits: int32(out.Commits)}
	var f *Failure
	switch {
	case err == nil:
		run.Result, run.Message = RunOK, fmt.Sprintf("Entraron %d confirmaciones.", out.Commits)
		if out.Commits == 0 {
			run.Result, run.Message = RunNothing, "Sin novedades en el origen."
		}
		if _, e := s.Q.MirrorSynced(ctx, store.MirrorSyncedParams{ID: id, LastUpstreamSha: out.Upstream, LastHead: out.Head, LastTx: out.Tx, LastCount: int32(out.Commits)}); e != nil {
			slog.Error("espejo: no se pudo guardar el avance", "espejo", id, "error", e)
			return e
		}
		if out.Commits > 0 {
			s.mirrorAuditByID(ctx, m, ActMirrorSynced, map[string]any{"confirmaciones": out.Commits, "desde": short(out.From), "hasta": short(out.To)})
		}
	case errors.As(err, &f) && f.Permanent:
		s.savePartial(ctx, m, out)
		msg := motivo.Limpio(Redact(f.Msg, ""))
		if _, e := s.Q.PauseMirror(ctx, store.PauseMirrorParams{ID: id, PauseReason: f.Code, Error: msg}); e != nil {
			return e
		}
		run.Result, run.Message = RunPaused, msg
		s.tellMirror(ctx, m, "Se pausó el espejo de un proyecto tuyo", msg)
		s.mirrorAuditByID(ctx, m, ActMirrorPaused, map[string]any{"motivo": f.Code})
	case ctx.Err() != nil: // el servidor se apaga: la cola lo reintenta al volver
		s.savePartial(context.WithoutCancel(ctx), m, out)
		_ = s.Q.ReleaseMirror(context.WithoutCancel(ctx), id)
		return ctx.Err()
	default:
		s.savePartial(ctx, m, out)
		const failed = "No se pudo sincronizar. Se vuelve a probar en el próximo turno."
		var msg string
		if errors.As(err, &f) {
			msg = motivo.Limpio(f.Msg)
		} else {
			msg = motivo.De(err, failed)
		}
		if !final {
			_ = s.Q.ReleaseMirror(ctx, id)
			slog.Warn("espejo: falló un intento", "espejo", id, "error", err)
			return err
		}
		if _, e := s.Q.MirrorFailed(ctx, store.MirrorFailedParams{ID: id, Error: msg}); e != nil {
			return e
		}
		run.Result, run.Message = RunFailed, msg
		if m.Error == "" { // solo el primero de una racha: la siguiente corrida fallida no repite el aviso
			s.tellMirror(ctx, m, "Falló el espejo de un proyecto tuyo", msg)
		}
	}
	if e := s.Q.InsertMirrorRun(ctx, run); e != nil {
		slog.Warn("espejo: no se pudo anotar la corrida", "espejo", id, "error", e)
	}
	_ = s.Q.PruneMirrorRuns(ctx, id)
	return nil
}

// savePartial guarda hasta dónde llegó jig cuando `git_push` entró algunas confirmaciones antes de fallar, para que el siguiente intento
// no lo tome por una divergencia.
func (s *Service) savePartial(ctx context.Context, m store.ProjectMirror, out mirrorOutcome) {
	if !out.Pushed {
		return
	}
	_, err := s.Q.MirrorSynced(ctx, store.MirrorSyncedParams{ID: m.ID, LastUpstreamSha: out.Upstream, LastHead: out.Head, LastTx: out.Tx, LastCount: int32(out.Commits)})
	if err != nil {
		slog.Warn("espejo: no se pudo guardar el avance parcial", "espejo", m.ID, "error", err)
	}
}

func (s *Service) mirrorAuditByID(ctx context.Context, m store.ProjectMirror, act string, detail map[string]any) {
	ctx, cancel := audit.Detach(ctx)
	defer cancel()
	p, err := s.Q.GetProjectByID(ctx, m.ProjectID)
	if err != nil {
		return
	}
	if err := s.mirrorAudit(ctx, s.Q, nil, p, act, detail); err != nil {
		slog.Warn("espejo: no se pudo escribir la auditoría", "espejo", m.ID, "error", err)
	}
}

// syncMirror es el algoritmo de docs/ESPEJO-ENTRANTE.md. Un *Failure permanente pausa el espejo; cualquier otro error se reintenta.
func (s *Service) syncMirror(ctx context.Context, m store.ProjectMirror) (mirrorOutcome, error) {
	var out mirrorOutcome
	p, err := s.Q.GetProjectByID(ctx, m.ProjectID)
	if err != nil {
		return out, err
	}
	u, err := s.Policy.CheckGit(ctx, m.Url)
	if err != nil {
		return out, &Failure{Code: CodeNotFound, Permanent: true, Msg: "La dirección del origen ya no es válida: " + motivo.De(err, "revísala.")}
	}
	token := ""
	if len(m.TokenSealed) > 0 {
		if token, err = s.open(m.ID, m.TokenSealed); err != nil {
			return out, &Failure{Code: PauseToken, Permanent: true, Msg: "No se pudo abrir el token guardado: pega uno nuevo y reanuda."}
		}
	}
	dir := s.mirrorDir(m.ID)
	var key *sshSession
	var sshEnv []string
	if u.Scheme == "ssh" {
		k, err := s.Q.GetDeployKey(ctx, p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, &Failure{Code: PauseToken, Permanent: true, Msg: "Este proyecto no tiene llave: desactiva el espejo y actívalo de nuevo."}
		}
		if err != nil {
			return out, err
		}
		if key, err = s.openSSH(ctx, u, p.ID, k.KeySealed); err != nil {
			return out, err
		}
		defer key.Close()
		sshEnv = key.env
	}
	// 1. traer lo nuevo del origen
	limit, release, err := s.mirrorRoom(ctx, m, dir)
	if err != nil {
		return out, err
	}
	// Lo apartado se suelta cuando ya no queda nada por bajar (antes de que jig escriba), con el clon ya medido.
	release = sync.OnceFunc(release)
	settle := func() {
		s.measureMirror(ctx, m.ID, dir)
		release()
	}
	defer settle()
	err = s.fetchUpstream(ctx, dir, u, m.Branch, token, sshEnv, limit)
	key.Close() // la llave no sigue en disco mientras jig entra los cambios
	if err != nil {
		var f *Failure
		if errors.As(err, &f) {
			f.Msg = Redact(f.Msg, token)
		}
		return out, err
	}
	tipOut, err := gitRun(ctx, dir, nil, "", "rev-parse", "-q", "--verify", upstreamRef+"^{commit}")
	if err != nil {
		return out, &Failure{Code: PauseBranchGone, Permanent: true, Msg: "La rama «" + m.Branch + "» no trae confirmaciones."}
	}
	upTip := strings.TrimSpace(tipOut)
	// 2. dónde está jig
	mir, err := s.JD.GitMirror(ctx, p.JigdProject, true)
	if err != nil {
		return out, jigdFailure(err)
	}
	if mir.HeadCommit == nil || *mir.HeadCommit == "" {
		return out, &Failure{Code: PauseNoCommonBase, Permanent: true, Msg: "jig todavía no tiene espejo git de este proyecto."}
	}
	head := *mir.HeadCommit
	out.Head, out.Tx, out.Upstream = head, int64(mir.Tip), m.LastUpstreamSha
	// 3. divergencia local: jig tiene @N que git no conoce
	if m.LastTx != 0 && int64(mir.Tip) != m.LastTx {
		return out, &Failure{Code: PauseDiverged, Permanent: true,
			Msg: fmt.Sprintf("El tronco de jig avanzó por otro lado (ahora llega a @%d y el espejo lo dejó en @%d): hay cambios que git no conoce. Revísalos y, si quieres seguir, reanuda: jighub nunca fuerza.", mir.Tip, m.LastTx)}
	}
	// 4. punto común
	chain, drop, err := firstParentChain(ctx, dir, upTip)
	if err != nil {
		return out, err
	}
	defer drop() // una lista muy larga sigue viva hasta el final de la corrida
	linear := false
	for _, c := range chain {
		if c.Sha == head {
			linear = true
		}
	}
	if !linear && !hasCommit(ctx, dir, head) {
		path := ""
		if mir.Path != nil {
			path = *mir.Path
		}
		if err := s.fetchJigMirror(ctx, dir, path, head, limit); err != nil {
			return out, err
		}
	}
	settle()
	idx, synthetic, err := anchor(ctx, dir, chain, head, m.LastUpstreamSha)
	if err != nil {
		return out, err
	}
	out.Upstream = chain[idx].Sha
	if idx == 0 { // jig ya está en la punta del origen
		return out, nil
	}
	fresh := make([]chainEntry, 0, idx) // de la más vieja a la más nueva
	for i := idx - 1; i >= 0; i-- {
		fresh = append(fresh, chain[i])
	}
	out.From, out.To = chain[idx].Sha, upTip
	// Se mide como en una importación antes de que jig lo vea: lo que pasó por las confirmaciones nuevas y el árbol de la punta.
	for _, m := range []struct {
		rev     string
		history bool
	}{{out.From + ".." + out.To, true}, {out.To, false}} {
		if _, err := Analyze(ctx, dir, m.rev, false, m.history); err != nil {
			return out, err
		}
	}
	// 5. entrar las confirmaciones, por tandas: cada `git_push` lleva su token
	for len(fresh) > 0 {
		batch := fresh[:min(len(fresh), mirrorBatch)]
		end := batch[len(batch)-1].Sha
		sha := end
		if synthetic {
			if sha, err = syntheticChain(ctx, dir, head, batch); err != nil {
				return out, err
			}
		}
		if err := gitsandbox.CheckRepo(dir); err != nil { // jigd ve otras carpetas: se revisa lo que se le entrega
			return out, &Failure{Code: CodeGit, Permanent: true, Msg: "El espejo no se trae: " + motivo.De(err, "no se pudo revisar el repositorio traído.")}
		}
		pushed, err := s.JD.GitPush(jigd.WithMirror(ctx, m.ID), p.JigdProject, dir, sha, head)
		if err != nil {
			// Puede que algunas ya hayan entrado: se relee dónde quedó jig para no tomarlo por una divergencia.
			// También si la corrida se quedó sin plazo o se canceló: sin releer, la siguiente lo tomaría por una divergencia.
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			if cur, e := s.JD.GitMirror(rctx, p.JigdProject, true); e == nil && cur.HeadCommit != nil && int64(cur.Tip) != out.Tx {
				out.Head, out.Tx, out.Pushed = *cur.HeadCommit, int64(cur.Tip), true
			}
			return out, pushFailure(err)
		}
		if pushed.Commits == 0 {
			pushed.Commits = len(batch) // las que no cambiaban nada no tienen @N, pero se procesaron
		}
		out.Commits += pushed.Commits
		out.Head, out.Tx, out.Upstream = pushed.Head, int64(pushed.Tx), end
		fresh = fresh[len(batch):]
		if len(fresh) == 0 {
			break
		}
		out.Pushed = true
		if pushed.Head != sha { // jig escribió otra cabeza, que el clon no tiene: lo que falta va en la próxima corrida
			out.To = end
			break
		}
		head = pushed.Head
	}
	return out, nil
}

// pushFailure traduce un error de `git_push` a un Failure: los que piden a una persona pausan el espejo; los de red, se reintentan.
func pushFailure(err error) error {
	var je *jigd.Error
	if errors.Is(err, jigd.ErrUnavailable) {
		return &Failure{Code: CodeJigd, Msg: "El proyecto no responde ahora mismo. Se reintenta solo."}
	}
	// El detalle de jig va al registro; en la pantalla queda qué pasó y qué hacer.
	slog.Warn("espejo: jig no aceptó los cambios del origen", "error", err)
	if !errors.As(err, &je) {
		return &Failure{Code: CodeJigd, Msg: "No se pudieron traer los cambios. Se reintenta solo."}
	}
	// `Busy` es «vuelve a intentarlo», aunque el mensaje diga que una confirmación no entró o que el tronco avanzó (jig estaba
	// entrando lo de otros a la vez): va antes de lo que se decide por el texto.
	if je.Code == "Busy" {
		return &Failure{Code: CodeJigd, Msg: "El proyecto está ocupado ahora mismo. Se reintenta solo."}
	}
	// El token caducó antes de acabar la tanda: lo que entró se queda y el resto va en el siguiente intento. Va antes de lo que se
	// decide por el texto, porque jig dice además que la confirmación no entró.
	if je.Code == "Unauthenticated" {
		return &Failure{Code: CodeJigd, Msg: "La entrada de cambios tardó demasiado y se cortó. Se reintenta solo."}
	}
	// Una negativa del emisor de jighub (op `token`): la corrida siguiente vuelve a mirar el espejo y dice qué falta.
	if je.Op == "token" {
		return &Failure{Code: CodeJigd, Msg: "No se pudieron traer los cambios. Se reintenta solo."}
	}
	low := strings.ToLower(je.Message)
	if msg, ok := filtro.Refusal(err); ok {
		return &Failure{Code: PauseRefused, Permanent: true, Msg: msg}
	}
	var review *jigd.ReviewError
	var shut *jigd.ClosedGate
	switch {
	case errors.As(err, &shut): // una congelación acaba sola: no se pausa el espejo
		return &Failure{Code: CodeJigd, Msg: "El proyecto está congelado y los cambios del origen esperan. Se reintenta solo."}
	case errors.As(err, &review): // antes que el Forbidden de abajo: no es un permiso que falte
		return &Failure{Code: PauseReview, Permanent: true, Msg: MirrorHeldByReview}
	case je.Code == "Forbidden" || je.Code == "Unauthorized":
		return &Failure{Code: PausePermission, Permanent: true, Msg: "Esta instalación no tiene permiso para traer cambios a este proyecto. Avisa a quien la administra."}
	case strings.Contains(low, "el tronco avanzó"):
		return &Failure{Code: PauseDiverged, Permanent: true, Msg: "El proyecto cambió aquí mientras se traían los cambios del origen."}
	case strings.Contains(low, "non-fast-forward") || strings.Contains(low, "último estado del tronco"):
		return &Failure{Code: PauseNoCommonBase, Permanent: true, Msg: "La historia del origen ya no coincide con la de este proyecto (puede que la hayan reescrito)."}
	case strings.Contains(low, "no entró") || strings.Contains(low, "pendiente de aprobación"):
		return &Failure{Code: PauseRefused, Permanent: true, Msg: "Un cambio del origen no entró: no pasó la comprobación del proyecto o espera que alguien lo apruebe."}
	case je.Code == "Unsupported": // reintentar no cambia nada
		return &Failure{Code: PauseUnsupported, Permanent: true, Msg: MirrorNotHere}
	case je.Code == "InvalidArgument" || je.Code == "NotFound":
		return &Failure{Code: PauseRefused, Permanent: true, Msg: "El proyecto no aceptó los cambios del origen. Revisa la dirección y la rama."}
	}
	return &Failure{Code: CodeJigd, Msg: "No se pudieron traer los cambios. Se reintenta solo."}
}

// DeployKey devuelve la clave pública del proyecto, si tiene una.
func (s *Service) DeployKey(ctx context.Context, projectID uuid.UUID) (string, bool, error) {
	k, err := s.Q.GetDeployKey(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return k.PublicKey, err == nil, err
}

// MirrorURL devuelve la dirección del espejo sin datos sensibles (para mostrarla): el token nunca se guarda en ella.
func MirrorURL(m store.ProjectMirror) string {
	if u, err := url.Parse(m.Url); err == nil && u.Scheme != "ssh" { // por ssh el usuario es parte de la dirección y no es secreto
		u.User = nil
		return u.String()
	}
	return m.Url
}
