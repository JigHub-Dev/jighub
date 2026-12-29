package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/gitsandbox"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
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
var (
	PushMirrorSoon    = textos.EntregaBEnvioSinAbrir.En(idioma.ES)
	PushMirrorNotHere = textos.EntregaBEnvioNoAqui.En(idioma.ES)
	PushForbidden     = textos.EntregaBEnvioProhibido.En(idioma.ES)
)

// Los motivos se guardan en español; textos.EntregaBEnvioGuardado los traduce al pintarlos.
var (
	pushLinkMsg      = textos.EntregaBEnvioSinEnlace.En(idioma.ES)
	pushPrivateMsg   = textos.EntregaBEnvioPrivados.En(idioma.ES)
	pushMovedMsg     = textos.EntregaBEnvioTraspasado.En(idioma.ES)
	pushContentMsg   = textos.EntregaBEnvioReglas.En(idioma.ES)
	pushRewrittenMsg = textos.EntregaBEnvioRehecha.En(idioma.ES)
	pushOwnerMsg     = textos.EntregaBEnvioSinDueno.En(idioma.ES)
	pushDivergedMsg  = textos.EntregaBEnvioDivergio.En(idioma.ES)
)

// forbiddenB, conflictB e invalidB son forbidden, conflict e invalid con la frase en los dos idiomas; Msg sigue en español.
func forbiddenB(t idioma.Texto) error { return textos.EntregaAConTexto(forbidden(t.En(idioma.ES)), t) }
func conflictB(t idioma.Texto) error {
	return textos.EntregaAConTexto(conflict("%s", t.En(idioma.ES)), t)
}
func invalidB(t idioma.Texto) error {
	return textos.EntregaAConTexto(invalid("%s", t.En(idioma.ES)), t)
}

const (
	pushTimeout      = 30 * time.Minute
	pushNotifyStreak = 3 // fallos pasajeros seguidos antes de avisar a quien lo configuró
)

// PushMirrorRequest es lo que pide el formulario.
type PushMirrorRequest struct {
	Project            store.Project
	URL, Branch, Token string
	AllowSecrets       []string // rutas confirmadas en el aviso de claves (claves.Stop)
	// TagEarlier: etiquetar también las versiones ya publicadas. Sin pedirlo, solo las que se publiquen desde ahora.
	TagEarlier bool
}

// PushMirrorsHere dice si en esta instalación se puede enviar: el interruptor (JIGHUB_GIT_PUSH_MIRROR), un git utilizable y un jigd
// que entregue la historia (`git_bundle`). Si no se puede preguntar, no.
func (s *Service) PushMirrorsHere(ctx context.Context) error {
	if s.PushMirrorOff {
		return forbiddenB(textos.EntregaBEnvioSinAbrir)
	}
	if !gitsandbox.Ready() {
		return forbiddenB(textos.EntregaBEnvioNoAqui)
	}
	ok, err := s.JD.AcceptsGitBundle(ctx)
	if err != nil {
		slog.Warn("envío: no se pudo preguntar a jigd", "error", err)
	}
	if err != nil || !ok {
		return forbiddenB(textos.EntregaBEnvioNoAqui)
	}
	return nil
}

// PushMirrorForbidden dice si las reglas de la organización prohíben enviar su código fuera.
func (s *Service) PushMirrorForbidden(ctx context.Context, orgID uuid.UUID) (bool, error) {
	org, err := s.Q.GetOrg(ctx, orgID)
	return org.ForbidPushMirror, err
}

// PushBlocked es por qué ahora no se puede enviar (la instalación, o la regla de la organización), en el idioma de ctx; vacío
// si se puede. Es lo que dicen la pantalla y la API.
func (s *Service) PushBlocked(ctx context.Context, orgID uuid.UUID) (string, error) {
	no, err := s.PushMirrorForbidden(ctx, orgID)
	if err != nil {
		return "", err
	}
	if err := s.PushMirrorsHere(ctx); err != nil {
		var ae *accounts.Error
		if !errors.As(err, &ae) {
			return "", err
		}
		return textos.EntregaAMensaje(ctx, err), nil
	}
	if no {
		return textos.EntregaBEnvioProhibido.T(ctx), nil
	}
	return "", nil
}

// PushRunning dice si hay un envío en marcha; una reserva de hace más de una hora se dio por perdida.
func PushRunning(m store.ProjectPushMirror) bool {
	return m.RunningSince.Valid && time.Since(m.RunningSince.Time) < time.Hour
}

// PushRetryAt es cuándo se vuelve a probar solo un envío que falló; cero si no hay reintento pendiente.
func PushRetryAt(m store.ProjectPushMirror, blocked string) time.Time {
	if m.Status == MirrorPaused || PushRunning(m) || blocked != "" || m.Failures <= 0 {
		return time.Time{}
	}
	return m.NextRunAt.Time
}

// PushError es lo que se enseña del último fallo, en el idioma de ctx: sin detalles del servidor ni credenciales.
func PushError(ctx context.Context, m store.ProjectPushMirror) string {
	return textos.EntregaEGuardado(ctx, textos.EntregaBEnvioGuardado(ctx, motivo.Limpio(m.Error)))
}

// pushPolicy son las defensas de red del envío, las mismas que las de los webhooks: nada interno, salvo que la instalación lo
// admita también para ellos (JIGHUB_WEBHOOKS_ALLOW_PRIVATE).
func (s *Service) pushPolicy() Policy {
	return Policy{AllowHTTP: s.PushAllowPrivate, AllowPrivate: s.PushAllowPrivate, Lookup: s.Policy.Lookup}
}

// mayPush: el proyecto está enlazado con jig y su organización permite enviar.
func (s *Service) mayPush(ctx context.Context, p store.Project) error {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return conflictB(textos.EntregaBEnvioSinEnlace)
	}
	no, err := s.PushMirrorForbidden(ctx, p.OrgID)
	if err != nil {
		return err
	}
	if no {
		return forbiddenB(textos.EntregaBEnvioProhibido)
	}
	return nil
}

// pushGuard: enviar el código fuera es de quien tiene `project.settings`. La confirmación de identidad la pide la web.
func (s *Service) pushGuard(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": string(authz.ProjectSettings)}}.By(c.Actor)) // idioma: no (auditoría)
		return forbiddenB(textos.EntregaBEnvioMantenedores)
	}
	return nil
}

// pushOwner: decidir adónde sale el código (encenderlo o cambiar su token) pide además `project.credentials`, como guardar
// una credencial en el espejo entrante: es de quien administra el proyecto, no de todo el que lo mantiene.
func (s *Service) pushOwner(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectCredentials, authz.ProjectRes(p)) {
		_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": string(authz.ProjectCredentials)}}.By(c.Actor)) // idioma: no (auditoría)
		return forbiddenB(textos.EntregaBEnvioSoloDueno)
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
		return m, textos.EntregaAConTexto(&accounts.Error{Kind: accounts.KindNotFound, Msg: textos.EntregaBEnvioNoHay.En(idioma.ES)}, textos.EntregaBEnvioNoHay)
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
		return none, forbiddenB(textos.EntregaBEnvioConSesion)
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
		return none, invalidB(textos.EntregaBEnvioSshSinToken)
	case bySSH && !SSHAvailable():
		return none, invalidB(textos.EntregaBEnvioSinSsh)
	case !bySSH && token == "":
		return none, invalidB(textos.EntregaBEnvioFaltaToken)
	}
	branch := strings.TrimSpace(in.Branch)
	if !validPushBranch(branch) {
		return none, invalidB(textos.EntregaBEnvioFaltaRama)
	}
	if s.EnqueuePushMirror == nil {
		return none, errors.New("la cola de trabajos no está conectada") // idioma: no (fallo interno, va a registros)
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
		return none, forbiddenB(textos.EntregaBEnvioProhibido)
	}
	err = tx.QueryRow(ctx, "SELECT org_id FROM projects WHERE id = $1 FOR SHARE", p.ID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && owner != p.OrgID {
		return none, conflictB(textos.EntregaBEnvioTraspasado)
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
		return none, conflictB(textos.EntregaBEnvioYaHay)
	}
	if err != nil {
		return none, err
	}
	detail := map[string]any{"destino": Remote(u), "rama": branch, "con_token": token != "", "con_llave": bySSH}
	if in.TagEarlier {
		if err := q.PushMirrorTagEarlier(ctx, id); err != nil {
			return none, err
		}
		detail["etiquetas_anteriores"] = true
	}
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
		return forbiddenB(textos.EntregaBEnvioReintentarWeb)
	}
	if err := s.mayPush(ctx, p); err != nil {
		return err
	}
	if m.OrgID != p.OrgID {
		return conflictB(textos.EntregaBEnvioTraspasado)
	}
	if token != "" {
		if err := s.pushOwner(ctx, c, p); err != nil {
			return err
		}
	}
	if token != "" && IsSSH(m.Url) {
		return invalidB(textos.EntregaBEnvioSshNoToken)
	}
	if m.RunningSince.Valid && time.Since(m.RunningSince.Time) < time.Hour {
		return conflictB(textos.EntregaBEnvioEnMarcha)
	}
	if s.EnqueuePushMirror == nil {
		return errors.New("la cola de trabajos no está conectada") // idioma: no (fallo interno, va a registros)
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
		return conflictB(textos.EntregaBEnvioParado)
	}
	if m.RunningSince.Valid && time.Since(m.RunningSince.Time) < time.Hour {
		return conflictB(textos.EntregaBEnvioEnMarcha)
	}
	if s.EnqueuePushMirror == nil {
		return errors.New("la cola de trabajos no está conectada") // idioma: no (fallo interno, va a registros)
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
		return forbiddenB(textos.EntregaBEnvioQuitarPersona)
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

// DuePushMirrors devuelve los destinos cuyo tronco avanzó desde lo último enviado o cuyo último intento falló. Mira la punta sin
// exportar nada.
func (s *Service) DuePushMirrors(ctx context.Context) ([]uuid.UUID, error) {
	if s.PushMirrorsHere(ctx) != nil {
		return nil, nil
	}
	if err := s.tellStoppedPushes(ctx); err != nil {
		return nil, err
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
		// Sin poder mirar la punta se intenta el envío, que anota el fallo y avisa: si no, se quedaba parado sin decirlo. Y uno
		// que falló se vuelve a intentar aunque no haya nada nuevo, como dice su mensaje.
		if err != nil {
			slog.Warn("envío: no se pudo mirar la punta", "envío", m.ID, "error", err)
		} else if mir.Tip == 0 || int64(mir.Tip) == m.LastTx && m.Error == "" {
			// Publicar una versión no mueve el tronco.
			tags, err := s.tagsDue(rls.WithOrg(ctx, m.OrgID), m)
			if err != nil {
				slog.Warn("envío: no se pudieron mirar las versiones", "envío", m.ID, "error", err)
			}
			if !tags || mir.Tip == 0 {
				if err := s.Q.PushMirrorIdle(ctx, m.ID); err != nil {
					return out, err
				}
				continue
			}
		}
		out = append(out, m.ID)
	}
	return out, nil
}

// tellStoppedPushes avisa de los envíos que se pararon sin que corriera ninguno: una regla de la organización o la cuenta que lo
// configuró borrada. Sin esto se quedaban parados sin que nadie lo supiera.
func (s *Service) tellStoppedPushes(ctx context.Context) error {
	stopped, err := s.Q.ListUntoldPushMirrors(ctx)
	if err != nil {
		return err
	}
	for _, m := range stopped {
		p, err := s.Q.GetProjectByID(ctx, m.ProjectID)
		if err != nil {
			slog.Warn("envío: no se pudo leer el proyecto", "envío", m.ID, "error", err)
			continue
		}
		// Primero se marca: con dos pasadas a la vez avisa una sola.
		if n, err := s.Q.PushMirrorTold(ctx, m.ID); err != nil {
			return err
		} else if n == 0 {
			continue
		}
		own := rls.WithOrg(ctx, m.OrgID)
		s.tellPush(own, m, p, "Se pausó el envío a un repositorio", m.Error) // idioma: no (se guarda en el aviso)
		if s.OnPushPaused != nil {
			s.OnPushPaused(own, p, m.PauseReason)
		}
		s.pushAudit(own, p, ActPushPaused, map[string]any{"motivo": m.PauseReason, "destino": m.Url})
	}
	return nil
}

// pushResult es lo que un envío dejó en el destino.
type pushResult struct {
	Sent bool
	Tx   int64
	Head string
	// Tags: lo que hay que anotar de las etiquetas (nil: nada). TagsErr: el código llegó y ellas no todas. TagsOnly: no
	// había código nuevo.
	Tags     *tagState
	TagsErr  error
	TagsOnly bool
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
		s.tellPush(ctx, m, project, "Se pausó el envío a un repositorio", msg) // idioma: no (se guarda en el aviso)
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
		return pause(ctx, PauseLink, textos.EntregaBEnvioOtroProyecto.En(idioma.ES))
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
		detail := map[string]any{"destino": m.Url, "rama": m.Branch, "hasta": "@" + strconv.FormatInt(res.Tx, 10)}
		if t := res.Tags; t != nil {
			skipped, err := json.Marshal(append([]SkippedTag{}, t.skipped...))
			if err != nil {
				return err
			}
			if err := s.Q.PushMirrorTags(wctx, store.PushMirrorTagsParams{ID: id, TagsSeen: append([]string{}, t.seen...), TagsSkipped: skipped}); err != nil {
				return err
			}
			if len(t.sent) > 0 {
				detail["etiquetas"] = t.sent
			}
		}
		if res.TagsOnly && res.TagsErr == nil && detail["etiquetas"] == nil {
			return s.Q.PushMirrorIdle(wctx, id) // nada salió; la reserva la suelta el defer
		}
		if res.TagsErr != nil {
			if err := s.Q.PushMirrorAdvanced(wctx, store.PushMirrorAdvancedParams{ID: id, LastTx: res.Tx, LastHead: res.Head}); err != nil {
				return err
			}
			s.pushAudit(wctx, project, ActPushSent, detail)
			return s.pushFailed(wctx, m, project, res.TagsErr, &settled)
		}
		if err := s.Q.PushMirrorSent(wctx, store.PushMirrorSentParams{ID: id, LastTx: res.Tx, LastHead: res.Head}); err != nil {
			return err
		}
		settled = true
		s.pushAudit(wctx, project, ActPushSent, detail)
		return nil
	case errors.As(err, &f) && f.Permanent:
		return pause(wctx, f.Code, motivo.Limpio(f.Msg))
	}
	return s.pushFailed(wctx, m, project, err, &settled)
}

// pushFailed anota un fallo pasajero; el reloj lo vuelve a intentar cada vez más tarde.
func (s *Service) pushFailed(ctx context.Context, m store.ProjectPushMirror, p store.Project, err error, settled *bool) error {
	failed := textos.EntregaBEnvioNoSePudo.En(idioma.ES)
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
		s.tellPush(ctx, m, p, "Falla el envío a un repositorio", msg) // idioma: no (se guarda en el aviso)
	}
	return nil
}

// pushJigd traduce un fallo de jigd al preparar el envío.
func pushJigd(err error) error {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == "Forbidden" || je.Code == "Unauthorized") {
		slog.Error("envío: jigd no deja a jighub leer el espejo git", "error", err)
		return &Failure{Code: PausePermission, Permanent: true, Msg: textos.EntregaBEnvioSinLeerCopia.En(idioma.ES)}
	}
	slog.Warn("envío: jigd no preparó la copia git", "error", err)
	return &Failure{Code: CodeJigd, Msg: textos.EntregaBEnvioNoResponde.En(idioma.ES)}
}

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// classifyPush traduce lo que dijeron git y el destino. Nada de su texto se guarda ni se enseña: va al registro. El orden
// importa: un «[remote rejected]» quiere decir que la credencial sirvió, así que lo que el destino explique al rechazar (una rama
// protegida que dice «not allowed to push») no se confunde con no poder entrar.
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
	again := func(code, msg string) *Failure {
		return &Failure{Code: code, Msg: oculto(msg, lastLine(out))}
	}
	noWrite := textos.EntregaBEnvioNoEscribe.En(idioma.ES)
	if u.Scheme == "ssh" {
		where, _ := DeployKeyPlace(Remote(u))
		noWrite = textos.EntregaBNoEscribeLlave.T(textos.EntregaAES(), where)
	}
	rejected := has("[remote rejected]")
	switch {
	// Antes que la red: git añade «the remote end hung up» a lo que dice del formato.
	case has("mismatched algorithms", "support this repository's hash algorithm"): // idioma: no (lo que dice git)
		return stop(PushRefused, textos.EntregaBEnvioDestinoSHA256.En(idioma.ES))
	case has("remote host identification has changed", "host key verification failed"):
		return stop(CodeHostKey, textos.EntregaBClaveServidor.T(textos.EntregaAES(), u.Hostname()))
	case has("gh001", "file size limit", "pack exceeds maximum", "returned error: 413", "request entity too large", "payload too large") ||
		rejected && has("larger than"): // idioma: no (lo que dice git)
		return stop(PushRefused, textos.EntregaBEnvioDestinoGrande.En(idioma.ES))
	case diskWords(low):
		if remoteDiskWords(low) {
			return again(CodeGit, textos.EntregaBEnvioDestinoNoGuardo.En(idioma.ES))
		}
		return again(CodeGit, textos.EntregaBEnvioDiscoServidor.En(idioma.ES))
	case has("unpacker error", "unpack-objects abnormal exit", "index-pack abnormal exit"):
		return again(CodeGit, textos.EntregaBEnvioDestinoNoGuardo.En(idioma.ES))
	case rejected && has("failed to lock", "cannot lock ref", "failed to update ref") && !has("cannot create"): // con «cannot create» no se arregla solo
		return again(CodeGit, textos.EntregaBEnvioDestinoOcupado.En(idioma.ES))
	case has("[rejected]") && has("non-fast-forward", "fetch first", "stale info", "already exists") || rejected && has("(non-fast-forward)"):
		return stop(PushDiverged, pushDivergedMsg)
	case rejected:
		return stop(PushRefused, textos.EntregaBEnvioRechazado.En(idioma.ES))
	case has("marked as read only", "read-only", "not allowed to push", "write access to repository not granted", "returned error: 403", "authentication failed",
		"could not read username", "could not read password", "invalid username or password", "http basic: access denied", "returned error: 401",
		"permission denied", "too many authentication failures") || has("permission to ") && has(" denied"):
		return stop(CodeAuth, noWrite)
	case has("[rejected]"):
		return stop(PushRefused, textos.EntregaBEnvioRechazado.En(idioma.ES))
	case has("repository not found", "returned error: 404", "does not appear to be a git repository", "repository does not exist", "could not be found"):
		return stop(CodeNotFound, textos.EntregaBEnvioNoExisteRepo.En(idioma.ES))
	case has("could not resolve", "timed out", "connection refused", "connection reset", "connection closed", "no route to host", "network is unreachable", // idioma: no (lo que dice git)
		"early eof", "the remote end hung up", "unexpected disconnect", "returned error: 5", "ssl", "tls"): // idioma: no (lo que dice git)
		return &Failure{Code: CodeNetwork, Msg: oculto(redCaida(low), lastLine(out))}
	}
	return &Failure{Code: CodeGit, Msg: oculto(textos.EntregaBEnvioGitFallo.En(idioma.ES), lastLine(out))}
}

// diskWords dice si un texto en minúsculas habla de un disco lleno.
func diskWords(low string) bool {
	return strings.Contains(low, "no space left on device") || strings.Contains(low, "disk quota exceeded") // idioma: no (lo que dice el sistema)
}

// remoteDiskWords: el disco lleno es el del destino, que lo cuenta en sus líneas («remote:») o al no poder abrir lo recibido.
func remoteDiskWords(low string) bool {
	for _, line := range strings.Split(low, "\n") {
		if diskWords(line) && strings.HasPrefix(strings.TrimSpace(line), "remote:") {
			return true
		}
	}
	return strings.Contains(low, "unpacker error")
}

// diskFull: el fallo es que a esta máquina no le queda sitio.
func diskFull(err error) bool {
	return err != nil && (errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || diskWords(strings.ToLower(err.Error())))
}

// diskFailure es el fallo pasajero de un envío sin sitio en el servidor.
func diskFailure(err error) *Failure {
	return &Failure{Code: CodeGit, Msg: oculto(textos.EntregaBEnvioDiscoServidor.En(idioma.ES), err)}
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
