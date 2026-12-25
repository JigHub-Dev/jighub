package onboarding

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/gitsandbox"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): cada @N del tronco principal se envía a un repositorio git de fuera. La
// historia la entrega jig (`git_bundle`: una confirmación por @N, determinista, y se niega si algo no puede salir); jighub la empuja
// (espejo_saliente_git.go), sin forzar nunca, con la credencial del proyecto y las mismas defensas de red que al importar. El trabajo
// de la cola está en internal/jobs.

// Estados del envío.
const (
	MirrorActive = "activo"
	MirrorPaused = "pausado"
)

// Motivos de pausa del envío que comparte con los errores de git.
const (
	PauseToken      = CodeAuth      // el servidor de git rechazó el token
	PauseKey        = "llave"       // por ssh: falta pegar la clave pública en el servidor de git
	PauseLink       = "enlace"      // el proyecto dejó de estar enlazado con su proyecto de jig (lo pone la base); no se reanuda solo
	PauseOwner      = "sin_permiso" // quien lo configuró ya no administra el proyecto
	PausePermission = "permiso"     // jigd no deja a jighub
)

// Acciones de auditoría del envío.
const (
	ActPushEnabled  = "project.push_mirror.enabled"
	ActPushSent     = "project.push_mirror.sent"
	ActPushRetried  = "project.push_mirror.retried"
	ActPushPaused   = "project.push_mirror.paused"
	ActPushDisabled = "project.push_mirror.disabled"
)

// Motivos de pausa propios del envío.
const (
	PushDiverged = "destino_divergio" // el destino tiene historia que jighub no envió: nunca se fuerza
	PushRefused  = "destino_rechazo"  // el destino no aceptó el envío (rama protegida, una regla suya)
	PushPrivate  = "rutas_privadas"   // jig.toml marca rutas que no salen
	PushContent  = "reglas_de_salida" // la instalación tiene reglas de contenido para la exportación de este proyecto
	PushRule     = "regla"            // las reglas de la organización lo prohíben
)

// PushMirrorSoon y PushMirrorNotHere son lo que se dice donde el envío no está.
const (
	PushMirrorSoon    = "El envío a un repositorio externo no está abierto en esta instalación."
	PushMirrorNotHere = "El envío a un repositorio externo no está disponible en esta instalación: no puede preparar la historia git del proyecto. Avisa a quien la administra."
	PushForbidden     = "Las reglas de la organización no permiten enviar el código a repositorios externos."
)

const (
	pushLinkMsg      = "Este proyecto no está enlazado con su proyecto de jig: no se envía nada. Mira el enlace con jig del proyecto."
	pushPrivateMsg   = "En la historia del proyecto hay archivos que `[export] private` del jig.toml marca como privados, ahora o cuando entraron. El envío manda la historia entera, así que no se envió nada."
	pushMovedMsg     = "El proyecto cambió de dueña: el envío se borra con el traspaso. Vuelve a cargar la página."
	pushContentMsg   = "La historia del proyecto incumple las reglas de esta instalación sobre lo que puede salir: no se envió nada. Habla con quien la administra."
	pushRewrittenMsg = "La historia del proyecto ya no continúa la de lo último enviado (se rehízo) y el destino conserva la anterior. No se fuerza: borra allí la rama y reintenta, o apaga el envío y configúralo hacia un repositorio vacío u otra rama."
	pushOwnerMsg     = "Quien configuró este envío ya no administra el proyecto. Revisa el destino y reinténtalo para que siga."
	pushDivergedMsg  = "El destino tiene historia que jighub no envió (alguien confirmó allí, o no estaba vacío). No se fuerza: usa un repositorio vacío u otra rama, o deja la rama como estaba, y reintenta."
	pushTimeout      = 30 * time.Minute
	pushNotifyStreak = 3 // fallos pasajeros seguidos antes de avisar a quien lo configuró
)

// PushMirrorRequest es lo que pide el formulario.
type PushMirrorRequest struct {
	Project            store.Project
	URL, Branch, Token string
	AllowSecrets       []string // rutas confirmadas en el aviso de claves (claves.Stop)
}

// PushMirrorsHere dice si en esta instalación se puede enviar: el interruptor (JIGHUB_GIT_PUSH_MIRROR), un git utilizable y un jigd
// que entregue la historia (`git_bundle`). Si no se puede preguntar, no.
func (s *Service) PushMirrorsHere(ctx context.Context) error {
	if s.PushMirrorOff {
		return forbidden(PushMirrorSoon)
	}
	if !gitsandbox.Ready() {
		return forbidden(PushMirrorNotHere)
	}
	ok, err := s.JD.AcceptsGitBundle(ctx)
	if err != nil {
		slog.Warn("envío: no se pudo preguntar a jigd", "error", err)
	}
	if err != nil || !ok {
		return forbidden(PushMirrorNotHere)
	}
	return nil
}

// PushMirrorForbidden dice si las reglas de la organización prohíben enviar su código fuera.
func (s *Service) PushMirrorForbidden(ctx context.Context, orgID uuid.UUID) (bool, error) {
	org, err := s.Q.GetOrg(ctx, orgID)
	return org.ForbidPushMirror, err
}

// pushPolicy son las defensas de red del envío, las mismas que las de los webhooks: nada interno, salvo que la instalación lo
// admita también para ellos (JIGHUB_WEBHOOKS_ALLOW_PRIVATE).
func (s *Service) pushPolicy() Policy {
	return Policy{AllowHTTP: s.PushAllowPrivate, AllowPrivate: s.PushAllowPrivate, Lookup: s.Policy.Lookup}
}

// mayPush: el proyecto está enlazado con jig y su organización permite enviar.
func (s *Service) mayPush(ctx context.Context, p store.Project) error {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return conflict(pushLinkMsg)
	}
	no, err := s.PushMirrorForbidden(ctx, p.OrgID)
	if err != nil {
		return err
	}
	if no {
		return forbidden(PushForbidden)
	}
	return nil
}

// pushGuard: enviar el código fuera es de quien tiene `project.settings`. La confirmación de identidad la pide la web.
func (s *Service) pushGuard(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": string(authz.ProjectSettings)}}.By(c.Actor))
		return forbidden("El envío a un repositorio externo es de mantenedores del proyecto.")
	}
	return nil
}

// pushOwner: decidir adónde sale el código (encenderlo o cambiar su token) pide además `project.credentials`, como guardar
// una credencial en el espejo entrante: es de quien administra el proyecto, no de todo el que lo mantiene.
func (s *Service) pushOwner(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectCredentials, authz.ProjectRes(p)) {
		_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": string(authz.ProjectCredentials)}}.By(c.Actor))
		return forbidden("Solo un dueño del proyecto decide adónde se envía su código.")
	}
	return nil
}

// PushMirrorOf devuelve el destino del proyecto, si lo tiene.
func (s *Service) PushMirrorOf(ctx context.Context, projectID uuid.UUID) (store.ProjectPushMirror, bool, error) {
	m, err := s.Q.GetPushMirrorByProject(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

func (s *Service) loadPush(ctx context.Context, c accounts.Caller, p store.Project) (store.ProjectPushMirror, error) {
	if err := s.pushGuard(ctx, c, p); err != nil {
		return store.ProjectPushMirror{}, err
	}
	m, ok, err := s.PushMirrorOf(ctx, p.ID)
	if err != nil {
		return m, err
	}
	if !ok {
		return m, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Este proyecto no envía su código a ningún repositorio."}
	}
	return m, nil
}

func validPushBranch(b string) bool {
	return b != "" && ValidBranch(b) && !strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".") && !strings.HasSuffix(b, ".lock")
}

// EnablePushMirror configura el destino. Con https hace falta un token con permiso de escritura; con ssh usa la llave del proyecto
// (la crea si no la tiene) y nace pausado hasta que se pegue en el destino con escritura y se pulse «Reintentar».
func (s *Service) EnablePushMirror(ctx context.Context, c accounts.Caller, in PushMirrorRequest) (store.ProjectPushMirror, error) {
	var none store.ProjectPushMirror
	if err := s.PushMirrorsHere(ctx); err != nil {
		return none, err
	}
	p := in.Project
	if err := s.pushGuard(ctx, c, p); err != nil {
		return none, err
	}
	if err := s.pushOwner(ctx, c, p); err != nil {
		return none, err
	}
	if c.Actor.Token != nil {
		return none, forbidden("El envío se configura con tu sesión en la web, no con un token.")
	}
	if err := s.mayPush(ctx, p); err != nil {
		return none, err
	}
	token, err := cleanToken(in.Token)
	if err != nil {
		return none, err
	}
	u, err := s.pushPolicy().CheckGit(ctx, in.URL)
	if err != nil {
		return none, err
	}
	bySSH := u.Scheme == "ssh"
	switch {
	case bySSH && token != "":
		return none, invalid("Por ssh no se usa token: jighub entra con la llave del proyecto.")
	case bySSH && !SSHAvailable():
		return none, invalid("Este servidor no tiene cliente ssh: usa la dirección https o pide a quien administra jighub que lo instale.")
	case !bySSH && token == "":
		return none, invalid("Para escribir en el destino hace falta un token de acceso con permiso de escritura.")
	}
	branch := strings.TrimSpace(in.Branch)
	if !validPushBranch(branch) {
		return none, invalid("Escribe el nombre de la rama de destino (por ejemplo main).")
	}
	if s.EnqueuePushMirror == nil {
		return none, errors.New("la cola de trabajos no está conectada")
	}
	// Lo que se envía ya no se puede recoger: antes se mira la historia.
	confirmed, err := s.reviewPush(ctx, p, in.AllowSecrets)
	if err != nil {
		return none, err
	}
	id := uuid.New()
	var sealed []byte
	if token != "" {
		if sealed, err = s.seal(id, token); err != nil {
			return none, err
		}
	}
	by := c.Actor.ID
	keep, back, err := s.spendDaily(ctx, by)
	if err != nil {
		return none, err
	}
	defer back()
	u = s.pushPolicy().withGitSuffix(ctx, u, token, "git-receive-pack")
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return none, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", p.OrgID.String()); err != nil {
		return none, err
	}
	// Con las filas tomadas: ni un traspaso ni una regla nueva pasan entre la comprobación y el alta.
	var owner uuid.UUID
	var ruled bool
	if err := tx.QueryRow(ctx, "SELECT forbid_push_mirror FROM organizations WHERE id = $1 FOR SHARE", p.OrgID).Scan(&ruled); err != nil {
		return none, err
	}
	if ruled {
		return none, forbidden(PushForbidden)
	}
	err = tx.QueryRow(ctx, "SELECT org_id FROM projects WHERE id = $1 FOR SHARE", p.ID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && owner != p.OrgID {
		return none, conflict(pushMovedMsg)
	}
	if err != nil {
		return none, err
	}
	q := store.New(tx)
	status, reason := MirrorActive, ""
	if bySSH {
		status, reason = MirrorPaused, PauseKey
		if _, err := q.GetDeployKey(ctx, p.ID); errors.Is(err, pgx.ErrNoRows) {
			public, key, err := s.newDeployKey(p.ID, "jighub:"+p.Slug)
			if err != nil {
				return none, err
			}
			if err := q.CreateDeployKey(ctx, store.CreateDeployKeyParams{ProjectID: p.ID, OrgID: p.OrgID, PublicKey: public, KeySealed: key}); err != nil {
				return none, err
			}
		} else if err != nil {
			return none, err
		}
	}
	m, err := q.CreatePushMirror(ctx, store.CreatePushMirrorParams{ID: id, OrgID: p.OrgID, ProjectID: p.ID, Url: Remote(u), Branch: branch,
		TokenSealed: sealed, Status: status, PauseReason: reason, CreatedBy: &by})
	if store.IsUnique(err) {
		return none, conflict("Este proyecto ya envía a un repositorio. Apágalo antes de configurar otro.")
	}
	if err != nil {
		return none, err
	}
	detail := map[string]any{"destino": Remote(u), "rama": branch, "con_token": token != "", "con_llave": bySSH}
	confirmed.Audit(detail)
	if err := s.mirrorAudit(ctx, q, &c, p, ActPushEnabled, detail); err != nil {
		return none, err
	}
	if status == MirrorActive {
		if err := s.EnqueuePushMirror(ctx, tx, m.ID); err != nil {
			return none, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return none, err
	}
	keep()
	return m, nil
}

// reviewPush mira la historia antes de que el envío la saque de aquí (claves.Service.Review).
func (s *Service) reviewPush(ctx context.Context, p store.Project, allow []string) (*claves.Stop, error) {
	if s.Secrets == nil {
		return nil, nil
	}
	return s.Secrets.ReviewMirror(ctx, p, allow)
}

// RetryPushMirror envía ya, también lo que estaba pausado. `token`, si no está vacío, reemplaza al guardado. allow son las rutas
// confirmadas en el aviso de claves, que sale al volver a encender un envío parado.
func (s *Service) RetryPushMirror(ctx context.Context, c accounts.Caller, p store.Project, token string, allow ...string) error {
	if err := s.PushMirrorsHere(ctx); err != nil {
		return err
	}
	token, err := cleanToken(token)
	if err != nil {
		return err
	}
	m, err := s.loadPush(ctx, c, p)
	if err != nil {
		return err
	}
	if c.Actor.Token != nil {
		return forbidden("Reintentar un envío parado es con tu sesión en la web, no con un token.")
	}
	if err := s.mayPush(ctx, p); err != nil {
		return err
	}
	if m.OrgID != p.OrgID {
		return conflict(pushMovedMsg)
	}
	if token != "" {
		if err := s.pushOwner(ctx, c, p); err != nil {
			return err
		}
	}
	if token != "" && IsSSH(m.Url) {
		return invalid("Por ssh no se usa token.")
	}
	if m.RunningSince.Valid && time.Since(m.RunningSince.Time) < time.Hour {
		return conflict("Ya se está enviando. Espera a que termine.")
	}
	if s.EnqueuePushMirror == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	var sealed []byte
	if token != "" {
		if sealed, err = s.seal(m.ID, token); err != nil {
			return err
		}
	}
	var confirmed *claves.Stop
	if m.Status == MirrorPaused {
		if confirmed, err = s.reviewPush(ctx, p, allow); err != nil {
			return err
		}
	}
	by := c.Actor.ID
	keep, back, err := s.spendDaily(ctx, by)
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
	if _, err := q.RetryPushMirror(ctx, store.RetryPushMirrorParams{ID: m.ID, TokenSealed: sealed, CreatedBy: &by}); err != nil {
		return err
	}
	detail := map[string]any{"destino": m.Url, "token_nuevo": token != ""}
	confirmed.Audit(detail)
	if err := s.mirrorAudit(ctx, q, &c, p, ActPushRetried, detail); err != nil {
		return err
	}
	if err := s.EnqueuePushMirror(ctx, tx, m.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	keep()
	return nil
}

// PushNowMirror pide ya un envío de un destino activo. Es lo que hace la API: no enciende nada parado ni cambia quién responde.
func (s *Service) PushNowMirror(ctx context.Context, c accounts.Caller, p store.Project) error {
	if err := s.PushMirrorsHere(ctx); err != nil {
		return err
	}
	m, err := s.loadPush(ctx, c, p)
	if err != nil {
		return err
	}
	if err := s.mayPush(ctx, p); err != nil {
		return err
	}
	if m.Status != MirrorActive {
		return conflict("El envío está parado: se reanuda en la web, confirmando tu identidad.")
	}
	if m.RunningSince.Valid && time.Since(m.RunningSince.Time) < time.Hour {
		return conflict("Ya se está enviando. Espera a que termine.")
	}
	if s.EnqueuePushMirror == nil {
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
	if err := s.mirrorAudit(ctx, store.New(tx), &c, p, ActPushRetried, map[string]any{"destino": m.Url}); err != nil {
		return err
	}
	if err := s.EnqueuePushMirror(ctx, tx, m.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	keep()
	return nil
}

// DisablePushMirror apaga el envío y olvida la credencial. Vale también con el interruptor de la instalación apagado.
func (s *Service) DisablePushMirror(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !c.Actor.IsHuman() {
		return forbidden("Quitar el envío a otro repositorio olvida su credencial y no se deshace: lo hace una persona.")
	}
	m, err := s.loadPush(ctx, c, p)
	if err != nil {
		return err
	}
	return s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		if err := q.DeletePushMirror(ctx, m.ID); err != nil {
			return err
		}
		return s.mirrorAudit(ctx, q, &c, p, ActPushDisabled, map[string]any{"destino": m.Url, "rama": m.Branch})
	})
}

// DuePushMirrors devuelve los destinos cuyo tronco avanzó desde lo último enviado. Mira la punta sin exportar nada.
func (s *Service) DuePushMirrors(ctx context.Context) ([]uuid.UUID, error) {
	if s.PushMirrorsHere(ctx) != nil {
		return nil, nil
	}
	due, err := s.Q.ListDuePushMirrors(ctx)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, m := range due {
		p, err := s.Q.GetProjectByID(ctx, m.ProjectID)
		if err != nil {
			slog.Warn("envío: no se pudo leer el proyecto", "envío", m.ID, "error", err)
			continue
		}
		mir, err := s.JD.GitMirror(ctx, p.JigdProject, false)
		if err != nil {
			slog.Warn("envío: no se pudo mirar la punta", "envío", m.ID, "error", err)
		}
		if err != nil || mir.Tip == 0 || int64(mir.Tip) == m.LastTx {
			if err := s.Q.PushMirrorIdle(ctx, m.ID); err != nil {
				return out, err
			}
			continue
		}
		out = append(out, m.ID)
	}
	return out, nil
}

// pushResult es lo que un envío dejó en el destino.
type pushResult struct {
	Sent bool
	Tx   int64
	Head string
}

// RunPushMirror hace un envío. `manual`: lo pidió una persona, y se envía aunque el tronco no se haya movido. Devuelve error solo si
// conviene que la cola lo reintente enseguida (turno ocupado, la base, el servidor apagándose); lo que falle del envío queda anotado.
func (s *Service) RunPushMirror(ctx context.Context, id uuid.UUID, manual bool) error {
	if s.PushMirrorsHere(ctx) != nil { // lo que ya estaba en la cola no hace nada
		return nil
	}
	m, err := s.Q.ClaimPushMirror(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // apagado, pausado, o ya hay otro envío
	}
	if err != nil {
		return err
	}
	settled := false
	defer func() {
		if !settled {
			late, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			_ = s.Q.ReleasePushMirror(late, id)
		}
	}()
	release, ok := takeTurn(s.turnKeys(ctx, m.OrgID, m.CreatedBy)...)
	if !ok {
		if manual {
			return ErrPersonBusy
		}
		return nil // el reloj lo vuelve a pedir
	}
	defer release()
	by, _, err := s.requester(ctx, m.CreatedBy)
	if err != nil {
		return err
	}
	project, err := s.Q.GetProjectByID(ctx, m.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	pause := func(ctx context.Context, reason, msg string) error {
		if err := s.Q.PausePushMirror(ctx, store.PausePushMirrorParams{ID: id, PauseReason: reason, Error: msg}); err != nil {
			return err
		}
		settled = true
		s.tellPush(ctx, m, project, "Se pausó el envío a un repositorio", msg)
		if s.OnPushPaused != nil {
			s.OnPushPaused(ctx, project, reason)
		}
		s.pushAudit(ctx, project, ActPushPaused, map[string]any{"motivo": reason, "destino": m.Url})
		return nil
	}
	// Antes de tocar nada: la fila sigue siendo del proyecto, el proyecto de jig es el mismo y quien lo configuró aún lo administra.
	if project.OrgID != m.OrgID { // traspasado: el destino y su credencial eran de la dueña de antes
		return s.Q.DeletePushMirror(ctx, id)
	}
	if no, err := s.PushMirrorForbidden(ctx, project.OrgID); err != nil {
		return err
	} else if no {
		return pause(ctx, PushRule, PushForbidden)
	}
	if project.JigdDoubtMs != nil || project.JigdUnlinkedName != nil {
		return pause(ctx, PauseLink, pushLinkMsg)
	}
	info, err := s.JD.ProjectInfo(ctx, project.JigdProject)
	if err != nil && !jigd.IsNotFound(err) { // sin saber cuál es, no se envía
		return s.pushFailed(ctx, m, project, pushJigd(err), &settled)
	}
	if err == nil && !accounts.SameJigPrint(project, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return pause(ctx, PauseLink, "En jig ese nombre es ahora otro proyecto: no se envió nada.")
	}
	may, err := s.Authz.Decide(ctx, by, authz.ProjectSettings, authz.ProjectRes(project))
	if err != nil {
		return err
	}
	if !may.Allowed {
		return pause(ctx, PauseOwner, pushOwnerMsg)
	}
	res, err := s.sendPush(authz.WithActor(ctx, func() authz.Actor { return by }), m, project, manual)
	// Con el plazo agotado todavía se anota; si el servidor se apaga, la cola lo reintenta al volver.
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	var f *Failure
	switch {
	case err == nil && !res.Sent:
		return s.Q.PushMirrorIdle(wctx, id) // la reserva la suelta el defer
	case err == nil:
		if err := s.Q.PushMirrorSent(wctx, store.PushMirrorSentParams{ID: id, LastTx: res.Tx, LastHead: res.Head}); err != nil {
			return err
		}
		settled = true
		s.pushAudit(wctx, project, ActPushSent, map[string]any{"destino": m.Url, "rama": m.Branch, "hasta": "@" + strconv.FormatInt(res.Tx, 10)})
		return nil
	case errors.As(err, &f) && f.Permanent:
		return pause(wctx, f.Code, motivo.Limpio(f.Msg))
	}
	return s.pushFailed(wctx, m, project, err, &settled)
}

// pushFailed anota un fallo pasajero; el reloj lo vuelve a intentar cada vez más tarde.
func (s *Service) pushFailed(ctx context.Context, m store.ProjectPushMirror, p store.Project, err error, settled *bool) error {
	const failed = "No se pudo enviar. Se vuelve a probar solo."
	var f *Failure
	var msg string
	if errors.As(err, &f) {
		msg = motivo.Limpio(f.Msg)
	} else {
		msg = motivo.De(err, failed)
	}
	slog.Warn("envío: falló un intento", "envío", m.ID, "error", err)
	row, e := s.Q.PushMirrorFailed(ctx, store.PushMirrorFailedParams{ID: m.ID, Error: msg})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil // lo apagaron mientras tanto
	}
	if e != nil {
		return e
	}
	*settled = true
	if row.Failures == pushNotifyStreak {
		s.tellPush(ctx, m, p, "Falla el envío a un repositorio", msg)
	}
	return nil
}

// pushJigd traduce un fallo de jigd al preparar el envío.
func pushJigd(err error) error {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == "Forbidden" || je.Code == "Unauthorized") {
		slog.Error("envío: jigd no deja a jighub leer el espejo git", "error", err)
		return &Failure{Code: PausePermission, Permanent: true, Msg: "Esta instalación no tiene permiso para leer la copia git del proyecto. Avisa a quien la administra."}
	}
	slog.Warn("envío: jigd no preparó la copia git", "error", err)
	return &Failure{Code: CodeJigd, Msg: "El proyecto no responde ahora mismo. Se reintenta solo."}
}

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// classifyPush traduce lo que dijeron git y el destino. Nada de su texto se guarda ni se enseña: va al registro.
func classifyPush(out string, u *url.URL) *Failure {
	low := strings.ToLower(out)
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(low, p) {
				return true
			}
		}
		return false
	}
	stop := func(code, msg string) *Failure {
		return &Failure{Code: code, Permanent: true, Msg: oculto(msg, lastLine(out))}
	}
	noWrite := "El destino no deja escribir: el token necesita permiso de escritura sobre ese repositorio y la rama no puede estar protegida."
	if u.Scheme == "ssh" {
		where, _ := DeployKeyPlace(Remote(u))
		noWrite = "El destino no deja escribir con la llave del proyecto. Añádela en " + where + " con permiso de escritura y reintenta."
	}
	switch {
	case has("remote host identification has changed", "host key verification failed"):
		return stop(CodeHostKey, "La clave del servidor «"+u.Hostname()+"» no es la que jighub conocía, así que no se conectó. Lo revisa quien administra jighub.")
	case has("marked as read only", "read-only", "not allowed to push", "write access to repository not granted", "returned error: 403", "authentication failed",
		"could not read username", "could not read password", "invalid username or password", "http basic: access denied", "returned error: 401",
		"permission denied", "too many authentication failures") || has("permission to ") && has(" denied"):
		return stop(CodeAuth, noWrite)
	case has("[rejected]") && has("non-fast-forward", "fetch first", "stale info", "already exists"):
		return stop(PushDiverged, pushDivergedMsg)
	case has("[remote rejected]", "[rejected]"):
		return stop(PushRefused, "El destino no aceptó el envío (una rama protegida o una regla suya, como la que frena claves en el código). Revísalo allí y reintenta.")
	case has("repository not found", "returned error: 404", "does not appear to be a git repository", "repository does not exist", "could not be found"):
		return stop(CodeNotFound, "No existe ese repositorio, o la credencial no lo puede ver.")
	case has("could not resolve", "timed out", "connection refused", "connection reset", "connection closed", "no route to host", "network is unreachable",
		"early eof", "the remote end hung up", "unexpected disconnect", "returned error: 5", "ssl", "tls"):
		return &Failure{Code: CodeNetwork, Msg: oculto(redCaida(low), lastLine(out))}
	}
	return &Failure{Code: CodeGit, Msg: oculto("git no pudo enviar al destino. Revisa la dirección y la rama.", lastLine(out))}
}

// tellPush deja un aviso en la bandeja de quien puede arreglar el envío (notify.IntegrationOwners).
func (s *Service) tellPush(ctx context.Context, m store.ProjectPushMirror, p store.Project, title, why string) {
	href := "/avisos"
	if org, err := s.Q.OrgByID(ctx, p.OrgID); err == nil {
		href = "/" + org.Slug + "/" + p.Slug + "/ajustes/envio"
	}
	to, err := notify.IntegrationOwners(ctx, s.Q, s.Authz, p.OrgID, &p, m.CreatedBy)
	if err != nil {
		slog.Warn("envío: no se pudo saber a quién avisar", "envío", m.ID, "error", err)
	}
	for _, user := range to {
		if _, err := s.Q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: &m.ProjectID, Kind: "espejo-fallido", Urgency: "inmediata",
			Subject: "envio:" + m.ID.String(), Title: title + " de " + p.Slug, Body: why, Href: href, Detail: []byte("{}")}); err != nil {
			slog.Warn("envío: no se pudo avisar", "envío", m.ID, "error", err)
		}
	}
}

func (s *Service) pushAudit(ctx context.Context, p store.Project, act string, detail map[string]any) {
	ctx, cancel := audit.Detach(ctx)
	defer cancel()
	if err := s.mirrorAudit(ctx, s.Q, nil, p, act, detail); err != nil {
		slog.Warn("envío: no se pudo escribir la auditoría", "proyecto", p.ID, "error", err)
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

func (s *Service) mirrorAudit(ctx context.Context, q store.Querier, c *accounts.Caller, p store.Project, act string, detail map[string]any) error {
	ev := audit.Event{OrgID: &p.OrgID, Action: act, ResourceKind: "project", ResourceID: p.Slug, Detail: detail}
	if c != nil {
		ev.IP = c.IP
		ev = ev.By(c.Actor)
	}
	return audit.Write(ctx, q, ev)
}

// DeployKey devuelve la clave pública del proyecto, si tiene una.
func (s *Service) DeployKey(ctx context.Context, projectID uuid.UUID) (string, bool, error) {
	k, err := s.Q.GetDeployKey(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return k.PublicKey, err == nil, err
}
