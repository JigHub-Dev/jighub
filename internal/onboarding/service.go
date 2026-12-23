package onboarding

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/copiarajustes"
	"jighub/internal/espacio"
	"jighub/internal/filtro"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/reservas"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Acciones de auditoría de este paquete.
const (
	ActImportStarted  = "project.import.started"
	ActImportLaunched = "project.import.launched" // por ssh: ya se pegó la clave y entra en la cola
	ActImportFinished = "project.import.finished"
	ActImportFailed   = "project.import.failed"
	ActImportCanceled = "project.import.canceled"
	ActImportUndone   = "project.import.undone" // se borró de jig lo que una importación que no terminó había escrito
	ActProjectArchive = "project.archived"
	ActProjectRestore = "project.unarchived"
	ActProjectDeleted = "project.deleted"
	ActProjectImport  = "project.imported"
)

// Jigd es lo que este paquete necesita de jigd. *jigd.Client lo cumple; las pruebas pueden poner uno falso.
type Jigd interface {
	Projects(ctx context.Context) ([]string, error)
	ProjectCreate(ctx context.Context, project string, files map[string]string, human, agent string) (jigd.Created, error)
	ProjectDelete(ctx context.Context, project, confirm, agent string) (jigd.Deleted, error)
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	ExpectDelete(ctx context.Context, projectID string, heads map[string]uint64) (context.Context, error)
	ExpectProject(ctx context.Context, projectID string) (context.Context, error)
	GitImport(ctx context.Context, project, repo, branch string, history bool) (jigd.GitImported, error)
	ImportStatus(ctx context.Context, project string) (jigd.ImportStatus, error)
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
	// ProjectIDs: los proyectos de jig y sus identificadores (restaurado.go).
	ProjectIDs(ctx context.Context) ([]string, map[string]string, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	// Espejo entrante (docs/ESPEJO-ENTRANTE.md).
	GitMirror(ctx context.Context, project string, sync bool) (jigd.GitMirrorInfo, error)
	GitPush(ctx context.Context, project, gitdir, sha, base string) (jigd.GitPushed, error)
	// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): la historia git del tronco, también por la red.
	AcceptsGitBundle(ctx context.Context) (bool, error)
	GitBundle(ctx context.Context, project string, base uint64, path string, max int64) (jigd.GitBundle, error)
}

// Service reúne crear, importar, archivar y borrar proyectos.
type Service struct {
	Pool   *pgxpool.Pool
	Q      *store.Queries
	Authz  *authz.Authorizer
	JD     Jigd
	Policy Policy
	// WorkDir es donde se clonan los repositorios. jigd tiene que poder leerlo con la misma ruta (mismo equipo, o un volumen
	// compartido): `git_import` recibe una ruta absoluta del disco de jigd.
	WorkDir string
	// OpenOwnSpace deja publicar en el espacio propio (accounts.OpenOwnSpace); nil: no se abre nada.
	OpenOwnSpace func(context.Context, accounts.Caller, store.Organization, string) (store.Organization, error)
	MasterKey    []byte // 32 bytes: con ella se cifra el token de un repositorio privado mientras la importación lo necesita
	Cloud        bool   // en la nube el nombre en jigd lleva la organización delante
	MaxRepoBytes int64  // tope de un repositorio clonado; 0 sin tope
	SSHDir       string // known_hosts de ssh, persistente; vacío: WorkDir/ssh
	KeyDir       string // dónde se escribe una llave mientras git la usa; vacío: la carpeta temporal del sistema
	// Enqueue pone en la cola River el trabajo de una importación, dentro de la misma transacción que la fila.
	Enqueue func(ctx context.Context, tx pgx.Tx, importID uuid.UUID) error
	// Quota aplica el límite de proyectos del plan (modo cloud). nil: nada se limita.
	Quota *quota.Service
	// Copier pone las referencias automáticas y las propiedades de una plantilla en el proyecto creado desde ella. nil: no se
	// copian y se dice.
	Copier *copiarajustes.Service
	// Space aplica el tope de espacio del dueño a lo que escribe un proyecto nuevo. nil: nada se limita.
	Space         Space
	GitImportOff  bool // JIGHUB_GIT_IMPORT=off: no se importa desde una dirección ajena (importacion_git.go)
	GitMirrorOff  bool // JIGHUB_GIT_MIRROR=off: ningún espejo entrante trae nada (importacion_git.go)
	PushMirrorOff bool // JIGHUB_GIT_PUSH_MIRROR=off: nada se envía a repositorios externos (espejo_saliente.go)
	// PushAllowPrivate deja enviar a la red interna y por http, con la misma regla que los webhooks.
	PushAllowPrivate bool
	// Daily es el cupo diario de proyectos por persona (nil: sin cupo).
	Daily *accounts.DailyLimit
	// Remote es la dirección de jigd para quien está fuera (config.JigdRemoteURL); vacía: no se suben repositorios por red.
	Remote string
	// RemoveFiles borra del disco los archivos de un proyecto borrado y SweepFiles los que ya no son de nadie (internal/releases).
	RemoveFiles func(project uuid.UUID)
	SweepFiles  func(ctx context.Context)
	// Purged es la lista, fuera de la base, de lo eliminado para siempre: un proyecto borrado no vuelve al restaurar
	// (restaurado.go). Nil: no se anota.
	Purged *purgados.List
	// ConfirmClosed confirma en jig, ya registrado, que un proyecto que no es público no lo es allí (accounts.ConfirmClosed).
	ConfirmClosed func(ctx context.Context, jigdProject string)
	// AfterRegister se llama cuando un proyecto quedó registrado (por ejemplo, para poner al día su índice). Opcional.
	AfterRegister func(ctx context.Context, p store.Project)
	// EnqueueMirror pone en la cola una sincronización del espejo, dentro de la transacción de quien la pide. `manual`: la pidió una persona.
	EnqueueMirror func(ctx context.Context, tx pgx.Tx, mirrorID uuid.UUID, manual bool) error
	// EnqueuePushMirror pone en la cola un envío al repositorio externo, dentro de la transacción de quien lo pide.
	EnqueuePushMirror func(ctx context.Context, tx pgx.Tx, pushID uuid.UUID) error
	Now               func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- nombres ----

// CheckName valida un nombre y comprueba que está libre en jighub y en jigd. Devuelve el nombre corto y el de jigd.
func (s *Service) CheckName(ctx context.Context, org store.Organization, raw string) (slug, jigdName string, err error) {
	if slug, jigdName, err = s.checkFree(ctx, org, raw); err != nil {
		return "", "", err
	}
	if n, err := s.jigTaken(ctx, jigdName); err != nil {
		return "", "", err
	} else if n != "" {
		return "", "", jigNameConflict(n)
	}
	return slug, jigdName, nil
}

func jigNameConflict(n string) error {
	return conflict("Ya existe un proyecto de jig con el nombre «%s» en este servidor (aunque no esté en jighub). Elige otro.", n)
}

// jigTaken devuelve el nombre con el que jigd ya tiene un proyecto como jigdName ("" si está libre).
func (s *Service) jigTaken(ctx context.Context, jigdName string) (string, error) {
	names, err := s.JD.Projects(ctx)
	if err != nil {
		return "", fmt.Errorf("no se pudo preguntar a jigd por los nombres: %w", err)
	}
	for _, n := range names {
		if strings.EqualFold(n, jigdName) {
			return n, nil
		}
	}
	return "", nil
}

// checkFree es la parte de CheckName que solo mira la base.
func (s *Service) checkFree(ctx context.Context, org store.Organization, raw string) (slug, jigdName string, err error) {
	if slug, err = ValidateName(raw); err != nil {
		return "", "", err
	}
	jigdName = JigdName(s.Cloud, org.Slug, slug)
	if taken, err := s.Q.SlugTaken(ctx, store.SlugTakenParams{OrgID: org.ID, Slug: slug}); err != nil {
		return "", "", err
	} else if taken {
		return "", "", conflict("Ya hay un proyecto llamado «%s» en %s (o se está importando uno con ese nombre).", slug, org.Name)
	}
	// En toda la instalación: la seguridad por filas escondería la fila que otra organización conserva de ese nombre.
	if taken, err := s.Q.ProjectNameTaken(rls.Maintenance(ctx, "nombre de jig: lo que ya registró cualquier organización"), jigdName); err != nil {
		return "", "", err
	} else if taken {
		return "", "", conflict("Ese nombre ya lo usa otro proyecto de esta instalación. Elige otro.")
	}
	return slug, jigdName, nil
}

func (s *Service) mayCreate(ctx context.Context, c accounts.Caller, org store.Organization) error {
	if authz.DiskFull() {
		return forbidden(authz.DiskFullMessage)
	}
	if s.Authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		return nil
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.OrgProjectCreate)}}.By(c.Actor))
	return forbidden("Crear proyectos en " + org.Name + " pide ser mantenedor de la organización.")
}

func checkVisibility(v string) error {
	switch v {
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
		return nil
	}
	return invalid("La visibilidad es privado, interno o público.")
}

func cleanText(s string, max int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

// Space es el tope de espacio por dueño (*espacio.Service).
type Space interface {
	CheckRoom(ctx context.Context, org uuid.UUID, add int64) error
	ProjectAdded(ctx context.Context, p store.Project)
	Hold(ctx context.Context, org, id uuid.UUID, bytes int64) error
	Unhold(ctx context.Context, id uuid.UUID) error
	HoldFor(ctx context.Context, org, id uuid.UUID, bytes int64, ttl time.Duration) error
	Free(ctx context.Context, org uuid.UUID) (free int64, limited bool, err error)
	Rebalance(ctx context.Context, org uuid.UUID)
	Explain(ctx context.Context, org, viewer uuid.UUID, need int64) string
	// La copia que jig guarda al borrar la paga quien era dueño (espacio/copias.go).
	ExpectCopy(ctx context.Context, p store.Project) (note store.DeletedBackup, fresh bool, err error)
	ConfirmCopy(ctx context.Context, note store.DeletedBackup, bytes, expiresMs int64) error
	DropCopy(ctx context.Context, id uuid.UUID) error
}

// room frena lo que escribiría add bytes de un proyecto nuevo si al dueño no le caben.
func (s *Service) room(ctx context.Context, c accounts.Caller, org uuid.UUID, add int64) error {
	if s.Space == nil {
		return nil
	}
	err := s.Space.CheckRoom(ctx, org, add)
	var full *quota.Exceeded
	switch {
	case errors.As(err, &full):
		err = s.quotaRefused(ctx, c, err)
		var ae *accounts.Error
		if msg := s.Space.Explain(ctx, org, c.Actor.ID, 0); msg != "" && errors.As(err, &ae) {
			ae.Msg = msg
		}
		return err
	case errors.Is(err, espacio.ErrUnmeasured):
		return &Failure{Code: CodeJigd, Msg: "No se pudo comprobar el espacio porque jig no responde. Inténtalo de nuevo en un momento."}
	}
	return err
}

// quotaRefused traduce y anota en la auditoría un rechazo por cuota; cualquier otro error pasa igual.
func (s *Service) quotaRefused(ctx context.Context, c accounts.Caller, err error) error {
	err = accounts.AsQuotaError(err)
	accounts.QuotaRejected(ctx, s.Q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return err
}

// ---- crear un proyecto nuevo ----

// NewProject es lo que pide el formulario «Nuevo proyecto».
type NewProject struct {
	Org         store.Organization
	Name        string // nombre corto (y nombre en jig)
	Title       string // nombre para mostrar; vacío usa el corto
	Description string
	Visibility  string
	Initial     Initial
}

// allowsVisibility es accounts.CheckOrgAllows, abriendo antes el espacio propio si es ahí donde se publica.
func (s *Service) allowsVisibility(ctx context.Context, c accounts.Caller, org *store.Organization, visibility string) error {
	if s.OpenOwnSpace != nil {
		out, err := s.OpenOwnSpace(ctx, c, *org, visibility)
		if err != nil {
			return err
		}
		*org = out
	}
	return accounts.CheckOrgAllows(*org, visibility)
}

// Create crea el proyecto en jigd con los archivos iniciales (un `@1`) y lo registra en jighub con quien lo crea como dueño (si
// es un agente, la persona que responde por él). Es la única vía: la web, la API y con ella el MCP y `jh`. Con un token pide
// `project.create`, nace privado si no se dice otra cosa y no se publica.
func (s *Service) Create(ctx context.Context, c accounts.Caller, in NewProject) (store.Project, error) {
	may := s.mayCreate
	if c.Actor.Token != nil {
		may = s.mayCreateWithToken
	}
	if err := may(ctx, c, in.Org); err != nil {
		return store.Project{}, err
	}
	if c.Actor.Token != nil {
		if err := privateForTokens(&in.Visibility); err != nil {
			return store.Project{}, err
		}
	}
	if in.Visibility == "" { // no se dijo: la de la organización, si tiene una
		def, err := accounts.DefaultVisibility(rls.WithOrg(ctx, in.Org.ID), s.Q, in.Org)
		if err != nil {
			return store.Project{}, err
		}
		in.Visibility = def
	}
	if err := checkVisibility(in.Visibility); err != nil {
		return store.Project{}, err
	}
	if err := s.allowsVisibility(ctx, c, &in.Org, in.Visibility); err != nil { // antes de que jig escriba nada
		return store.Project{}, err
	}
	if err := accounts.CheckVisibilityRule(ctx, s.Q, in.Org.ID, in.Visibility); err != nil {
		return store.Project{}, err
	}
	// El formulario corre en mantenimiento (la organización se elige en él): desde aquí, solo la elegida.
	ctx = rls.WithOrg(ctx, in.Org.ID)
	slug, jigdName, err := s.checkFree(ctx, in.Org, in.Name)
	if err != nil {
		return store.Project{}, err
	}
	title, desc := cleanText(in.Title, 80), cleanText(in.Description, 500)
	if title == "" {
		title = slug
	}
	if err := accounts.CheckVisibleName(ctx, s.Q, title, in.Org.Slug); err != nil { // antes de que jig escriba nada
		return store.Project{}, err
	}
	if in.Initial.Year == 0 {
		in.Initial.Year = s.now().Year()
	}
	if strings.TrimSpace(in.Initial.Holder) == "" {
		in.Initial.Holder = in.Org.Name
	}
	in.Initial.Holder = cleanText(in.Initial.Holder, 80)
	tpl, ok := ParseTemplate(in.Initial.Template)
	if !ok {
		return store.Project{}, invalid("Esa plantilla no existe.")
	}
	in.Initial.Template = tpl.ID
	if !ValidLicense(in.Initial.License) {
		return store.Project{}, invalid("Esa licencia no está en la lista.")
	}
	if err := s.Daily.Check(ctx, c.Actor.ID); err != nil {
		return store.Project{}, err
	}
	files := in.Initial.Files(Names{Slug: slug, Jigd: jigdName, Title: title, Cloud: s.Cloud}, desc)
	if err := s.room(ctx, c, in.Org.ID, 1); err != nil {
		return store.Project{}, err
	}
	// Primero la base y después jig: nombre y plaza quedan apartados antes de que exista nada en jig (internal/reservas).
	res, err := reservas.Take(ctx, s.Pool, s.Quota, reservas.Request{Org: in.Org.ID, Slug: slug, JigdProject: jigdName, By: c.Actor.ID})
	if errors.Is(err, reservas.ErrTaken) {
		return store.Project{}, conflict("Ya hay un proyecto llamado «%s» en %s (o se está creando uno con ese nombre).", slug, in.Org.Name)
	}
	if err != nil {
		return store.Project{}, s.quotaRefused(ctx, c, err)
	}
	// Desde aquí, que la petición se cancele no corta el trabajo: o el proyecto queda registrado o la reserva se suelta.
	ctx = context.WithoutCancel(ctx)
	if _, err := s.writeInJig(ctx, res, jigdName, c.Actor, func(ctx context.Context, human, agent string) error {
		_, err := s.JD.ProjectCreate(ctx, jigdName, files, human, agent)
		return err
	}); err != nil {
		return store.Project{}, err
	}
	var p store.Project
	err = s.tx(ctx, &in.Org.ID, func(q *store.Queries) (err error) {
		if err = accounts.LockAccess(ctx, q, []uuid.UUID{in.Org.ID}, nil, c.Actor.ID); err != nil { // antes que la fila de la reserva
			return err
		}
		if err = reservas.Claim(ctx, q, s.Quota, res); err != nil {
			return accounts.AsQuotaError(err)
		}
		by := c.Actor.ID
		if p, err = s.register(ctx, q, c, in.Org, slug, title, desc, jigdName, in.Visibility, &by, ActProjectCreatedDetail(in)); err != nil {
			return err
		}
		return grantAgentProject(ctx, q, c.Actor, p)
	})
	if err != nil {
		reservas.Abandon(ctx, s.Pool, res)
		var uf *accounts.Error
		if errors.As(err, &uf) {
			return store.Project{}, fmt.Errorf("%w (el proyecto «%s» ya está escrito en jig: repite con los mismos datos y se registrará)", err, jigdName)
		}
		return store.Project{}, err
	}
	s.registered(ctx, p)
	return p, nil
}

// registered avisa de un proyecto recién registrado.
func (s *Service) registered(ctx context.Context, p store.Project) {
	if s.ConfirmClosed != nil && p.Visibility != authz.VisPublic {
		s.ConfirmClosed(ctx, p.JigdProject)
	}
	if s.Space != nil {
		s.Space.ProjectAdded(ctx, p)
	}
	if s.AfterRegister != nil {
		s.AfterRegister(ctx, p)
	}
}

// writeInJig pide a jigd que escriba el proyecto nuevo. Un nombre que jig ya tiene solo pasa si lo escribió este mismo pedido (un
// intento que se quedó a medias): se repite con el mismo `id` y jigd contesta lo de la primera vez solo en ese caso; si el
// proyecto es de otro contesta que ya existe. send hace el `project_create`. Si falla, suelta la reserva: la borra cuando jig
// seguro que no escribió nada (clean) y la abandona cuando pudo escribirlo.
func (s *Service) writeInJig(ctx context.Context, res reservas.Reservation, jigdName string, by authz.Actor,
	send func(ctx context.Context, human, agent string) error) (clean bool, err error) {
	n, err := s.jigTaken(ctx, jigdName)
	switch {
	case err != nil:
		reservas.Release(ctx, s.Pool, res)
		return true, err
	case n != "" && (!res.Orphan || n != jigdName):
		reservas.Release(ctx, s.Pool, res)
		return true, jigNameConflict(n)
	}
	// El mismo pedido (organización, nombre y cuenta) lleva siempre el mismo `id`; jigd le suma los archivos y quién firma.
	id := uuid.NewSHA1(res.Org, []byte("new\x00"+jigdName+"\x00"+by.ID.String()))
	human, agent := by.Handle, ""
	if !by.IsHuman() {
		human, agent = "", by.Handle
	}
	create := func() error { return send(jigd.WithRequestID(ctx, "new-"+id.String()), human, agent) }
	var refused *jigd.Error
	if n == "" {
		// Antes de pedírselo a jig: desde aquí ocupa disco, se borre luego o no.
		if err := s.Daily.Spend(ctx, by.ID, res.ID); err != nil {
			reservas.Release(ctx, s.Pool, res)
			return true, err
		}
		if err = create(); err != nil && !errors.As(err, &refused) {
			err = create() // sin respuesta: pudo escribirlo
		}
	} else {
		err = create()
	}
	switch {
	case err == nil:
		return false, nil
	case errors.As(err, &refused) && !jigd.IsBusy(err):
		reservas.Release(ctx, s.Pool, res) // jig contestó que no: no escribió nada
		if n != "" {
			return true, jigNameConflict(n)
		}
		_ = s.Daily.Refund(ctx, res.ID)
		return true, jigdFailure(err)
	}
	reservas.Abandon(ctx, s.Pool, res)
	return false, jigdFailure(err)
}

// ActProjectCreatedDetail es el detalle de auditoría de un proyecto nuevo (nunca lleva texto libre del usuario).
func ActProjectCreatedDetail(in NewProject) map[string]any {
	return map[string]any{"visibilidad": in.Visibility, "origen": "nuevo", "readme": in.Initial.Readme, "licencia": in.Initial.License,
		"gitignore": in.Initial.Gitignore, "jig.toml": in.Initial.JigToml, "plantilla": in.Initial.Template}
}

// register inserta el proyecto en jighub (o completa el que la sincronización de jigd ya había registrado), deja a quien lo crea como
// dueño y escribe la auditoría, todo en la transacción de q. La plaza de la cuota ya está tomada (reserva o importación en curso).
func (s *Service) register(ctx context.Context, q *store.Queries, c accounts.Caller, org store.Organization, slug, title, desc, jigdName, vis string, by *uuid.UUID, detail map[string]any) (store.Project, error) {
	// El cerrojo de acceso: a quien pidió el proyecto pueden haberlo sacado mientras se escribía en jig. Entonces el proyecto
	// queda privado y sin dueño propio.
	if err := accounts.LockAccess(ctx, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
		return store.Project{}, err
	}
	if by != nil {
		active, err := accounts.Active(ctx, q, c.Actor.ID)
		if err != nil {
			return store.Project{}, err
		}
		az, res := authz.New(q), authz.OrgRes(org.ID)
		if !active || !az.Can(ctx, c.Actor, authz.OrgProjectCreate, res) && !az.Can(ctx, c.Actor, authz.ProjectCreate, res) {
			vis, by = authz.VisPrivate, nil
		}
	}
	if vis == authz.VisPublic { // por si se hizo privada mientras se importaba
		fresh, err := q.GetOrg(ctx, org.ID)
		if err != nil {
			return store.Project{}, err
		}
		if err := accounts.CheckOrgAllows(fresh, vis); err != nil {
			return store.Project{}, err
		}
	}
	// La regla de la organización pudo cambiar mientras jig escribía o se importaba: lo que ya no admite nace privado.
	rules, err := accounts.RulesOfOrg(ctx, q, org.ID)
	if err != nil {
		return store.Project{}, err
	}
	if !accounts.VisibilityAllowed(rules, vis) {
		vis = authz.VisPrivate
	}
	p, err := q.AdoptOrCreateProject(ctx, store.AdoptOrCreateProjectParams{OrgID: org.ID, Slug: slug, Name: title, Description: desc, JigdProject: jigdName, Visibility: vis, CreatedBy: by})
	if errors.Is(err, pgx.ErrNoRows) || isUnique(err) {
		return store.Project{}, conflict("Ya hay un proyecto «%s» en %s.", slug, org.Name)
	}
	if err != nil {
		return store.Project{}, err
	}
	if c.Actor.IsHuman() && by != nil {
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: by, Role: string(authz.RoleOwner), CreatedBy: by}); err != nil {
			return store.Project{}, err
		}
	}
	if _, ok := detail["visibilidad"]; ok {
		detail["visibilidad"] = vis // la aplicada, que las reglas pueden haber cerrado
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ProjectCreated, ResourceKind: "project", ResourceID: org.Slug + "/" + slug, IP: c.IP, Detail: detail}.By(c.Actor)); err != nil {
		return store.Project{}, err
	}
	return p, nil
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func (s *Service) tx(ctx context.Context, org *uuid.UUID, fn func(q *store.Queries) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if org != nil {
		if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
			return err
		}
	}
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// jigdFailure traduce un error de jigd a algo que se le puede mostrar a la persona; el detalle va al registro.
func jigdFailure(err error) error {
	if msg, ok := filtro.Refusal(err); ok {
		return &Failure{Code: CodeJigd, Permanent: true, Msg: msg}
	}
	var je *jigd.Error
	switch {
	case errors.Is(err, jigd.ErrUnavailable):
		return &Failure{Code: CodeJigd, Msg: "El proyecto no responde ahora mismo. Inténtalo de nuevo en un momento."}
	case errors.As(err, &je) && je.Code == "Forbidden":
		slog.Error("crear proyecto: jigd no deja a jighub; el emisor necesita los alcances all:create y all:admin (docs/PROYECTOS.md)", "error", err)
		return &Failure{Code: CodeJigd, Permanent: true, Msg: "Esta instalación no tiene permiso para crear proyectos. Avisa a quien la administra."}
	case errors.As(err, &je) && je.Code == "Conflict":
		return conflict("Ese nombre ya existe. Elige otro.")
	case errors.As(err, &je) && (je.Code == "InvalidArgument" || je.Code == "NotFound" || je.Code == "BlockedPath" || je.Code == "CaseCollision"):
		return &Failure{Code: CodeJigd, Permanent: true, Msg: "No se aceptó el contenido. " + jigd.Plain(err)}
	}
	return &Failure{Code: CodeJigd, Msg: "No se pudo crear. " + jigd.Plain(err)}
}

// ---- token cifrado ----

// TokenKey es la clave con la que se cifran las credenciales de importaciones y espejos, derivada de la maestra
// (internal/rotarsecreto la necesita para cambiarla).
func TokenKey(master []byte) []byte {
	sum := sha256.Sum256(append([]byte("jighub/importar/token/v1\x00"), master...))
	return sum[:]
}

func (s *Service) aead() (cipher.AEAD, error) {
	if len(s.MasterKey) != 32 {
		return nil, errors.New("falta la clave maestra (JIGHUB_SECRET_KEY)")
	}
	blk, err := aes.NewCipher(TokenKey(s.MasterKey))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

func (s *Service) seal(id uuid.UUID, token string) ([]byte, error) {
	g, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, []byte(token), id[:]), nil
}

func (s *Service) open(id uuid.UUID, sealed []byte) (string, error) {
	g, err := s.aead()
	if err != nil {
		return "", err
	}
	if len(sealed) < g.NonceSize() {
		return "", errors.New("token cifrado ilegible")
	}
	b, err := g.Open(nil, sealed[:g.NonceSize()], sealed[g.NonceSize():], id[:])
	return string(b), err
}

// tokenTTL es cuánto vive el token guardado si la importación no termina antes.
const tokenTTL = 24 * time.Hour

func cleanToken(t string) (string, error) {
	t = strings.TrimSpace(t)
	if len(t) > 4096 || strings.ContainsAny(t, "\r\n\x00 \t") {
		return "", invalid("El token tiene espacios o saltos de línea: pégalo tal cual lo dio el servidor de git.")
	}
	return t, nil
}

// ---- importar desde git ----

// ImportRequest es lo que pide el formulario «Importar desde git».
type ImportRequest struct {
	Org         store.Organization
	URL         string
	Name        string // vacío: el último tramo de la dirección
	Title       string
	Description string
	Visibility  string
	Branch      string
	History     bool
	Token       string
}

// StartImport valida el encargo, deja la importación en la cola y devuelve su ficha. No toca git ni jigd: eso lo hace el trabajo.
// Por ssh genera la llave y la importación espera (LaunchImport) a que se pegue la clave pública.
func (s *Service) StartImport(ctx context.Context, c accounts.Caller, in ImportRequest) (store.ProjectImport, error) {
	if err := s.gitImport(); err != nil {
		return store.ProjectImport{}, err
	}
	if err := s.mayCreate(ctx, c, in.Org); err != nil {
		return store.ProjectImport{}, err
	}
	if err := checkVisibility(in.Visibility); err != nil {
		return store.ProjectImport{}, err
	}
	if err := s.allowsVisibility(ctx, c, &in.Org, in.Visibility); err != nil {
		return store.ProjectImport{}, err
	}
	if err := accounts.CheckVisibilityRule(ctx, s.Q, in.Org.ID, in.Visibility); err != nil {
		return store.ProjectImport{}, err
	}
	u, err := s.Policy.CheckGit(ctx, in.URL)
	if err != nil {
		return store.ProjectImport{}, err
	}
	bySSH := u.Scheme == "ssh"
	branch := strings.TrimSpace(in.Branch)
	if !ValidBranch(branch) {
		return store.ProjectImport{}, invalid("Ese nombre de rama no es válido.")
	}
	token, err := cleanToken(in.Token)
	if err != nil {
		return store.ProjectImport{}, err
	}
	if bySSH && token != "" {
		return store.ProjectImport{}, invalid("Por ssh no se usa token: jighub genera una llave para este proyecto.")
	}
	if bySSH && !SSHAvailable() {
		return store.ProjectImport{}, invalid("Este servidor no tiene cliente ssh: usa la dirección https o pide a quien administra jighub que lo instale.")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = NameFromURL(u)
	}
	if err := s.Daily.Check(ctx, c.Actor.ID); err != nil {
		return store.ProjectImport{}, err
	}
	u = s.Policy.withGitSuffix(ctx, u, token, "git-upload-pack")
	ctx = rls.WithOrg(ctx, in.Org.ID) // como en Create: desde aquí, solo la organización elegida
	slug, jigdName, err := s.CheckName(ctx, in.Org, name)
	if err != nil {
		return store.ProjectImport{}, err
	}
	title := cleanText(in.Title, 80)
	if title == "" {
		title = slug
	}
	if err := accounts.CheckVisibleName(ctx, s.Q, title, in.Org.Slug); err != nil {
		return store.ProjectImport{}, err
	}
	id := uuid.New()
	var sealed []byte
	var expires pgtype.Timestamptz
	if token != "" {
		if sealed, err = s.seal(id, token); err != nil {
			return store.ProjectImport{}, err
		}
		expires = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	if s.Enqueue == nil {
		return store.ProjectImport{}, errors.New("la cola de trabajos no está conectada")
	}
	var public string
	var key []byte
	if bySSH {
		if public, key, err = s.newDeployKey(id, "jighub:"+in.Org.Slug+"/"+slug); err != nil {
			return store.ProjectImport{}, err
		}
	}
	if err := s.room(ctx, c, in.Org.ID, 1); err != nil {
		return store.ProjectImport{}, err
	}
	by := c.Actor.ID
	var imp store.ProjectImport
	// La fila y el trabajo de la cola entran en la misma transacción: o están los dos o ninguno.
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return imp, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", in.Org.ID.String()); err != nil {
		return imp, err
	}
	q := store.New(tx)
	// La fila de la importación ocupa su plaza desde ahora: la cuota se mira con la organización bloqueada antes de insertarla.
	if err := s.Quota.Check(ctx, q, in.Org.ID, quota.Projects, 1); err != nil {
		_ = tx.Rollback(ctx)
		return imp, s.quotaRefused(ctx, c, err)
	}
	imp, err = q.CreateImport(ctx, store.CreateImportParams{ID: id, OrgID: in.Org.ID, RequestedBy: &by, SourceUrl: Remote(u), Branch: branch, History: in.History,
		Slug: slug, Name: title, Description: cleanText(in.Description, 500), Visibility: in.Visibility, JigdProject: jigdName, TokenSealed: sealed, TokenExpiresAt: expires})
	if isUnique(err) {
		return store.ProjectImport{}, conflict("Ya se está importando un proyecto con ese nombre.")
	}
	if err != nil {
		return imp, err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &in.Org.ID, Action: ActImportStarted, ResourceKind: "import", ResourceID: id.String(), IP: c.IP,
		Detail: map[string]any{"origen": Remote(u), "rama": branch, "historia": in.History, "con_token": token != "", "con_llave": bySSH, "proyecto": in.Org.Slug + "/" + slug}}.By(c.Actor)); err != nil {
		return imp, err
	}
	if bySSH {
		if imp, err = q.AwaitImportKey(ctx, store.AwaitImportKeyParams{ID: id, SshPublicKey: public, SshKeySealed: key}); err != nil {
			return imp, err
		}
	} else if err := s.Enqueue(ctx, tx, id); err != nil {
		return imp, fmt.Errorf("no se pudo poner la importación en la cola: %w", err)
	}
	return imp, tx.Commit(ctx)
}
