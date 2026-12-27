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
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/copiarajustes"
	"jighub/internal/espacio"
	"jighub/internal/filtro"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/reservas"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Acciones de auditoría de este paquete.
const (
	ActProjectArchive = "project.archived"
	ActProjectRestore = "project.unarchived"
	ActProjectDeleted = "project.deleted"
)

// CreationClosedMessage es lo que se anota en lo que se para porque su cuenta todavía no puede hacer llegar código a jig
// (JIGHUB_PROJECT_CREATION).
const CreationClosedMessage = "Crear proyectos y traerles código se abrirá pronto." // idioma: no (se guarda en lo que se para)

// Jigd es lo que este paquete necesita de jigd. *jigd.Client lo cumple; las pruebas pueden poner uno falso.
type Jigd interface {
	Projects(ctx context.Context) ([]string, error)
	ProjectCreate(ctx context.Context, project string, files map[string]string, human, agent string) (jigd.Created, error)
	ProjectDelete(ctx context.Context, project, confirm, agent string) (jigd.Deleted, error)
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	ExpectDelete(ctx context.Context, projectID string, heads map[string]uint64) (context.Context, error)
	ExpectProject(ctx context.Context, projectID string) (context.Context, error)
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
	// ProjectIDs: los proyectos de jig y sus identificadores (restaurado.go).
	ProjectIDs(ctx context.Context) ([]string, map[string]string, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): la historia git del tronco, también por la red.
	GitMirror(ctx context.Context, project string, sync bool) (jigd.GitMirrorInfo, error)
	AcceptsGitBundle(ctx context.Context) (bool, error)
	GitBundle(ctx context.Context, project string, base uint64, path string, max int64) (jigd.GitBundle, error)
	// GitCommits: qué confirmación es cada @N, para las etiquetas de las versiones.
	GitCommits(ctx context.Context, project string, from, to uint64) ([]jigd.GitCommit, error)
}

// Service reúne crear, archivar y borrar proyectos, y el envío a un repositorio externo.
type Service struct {
	Pool   *pgxpool.Pool
	Q      *store.Queries
	Authz  *authz.Authorizer
	JD     Jigd
	Policy Policy
	// WorkDir es la carpeta de trabajo: ahí se arma el repositorio temporal de cada envío.
	WorkDir string
	// OpenOwnSpace deja publicar en el espacio propio (accounts.OpenOwnSpace); nil: no se abre nada.
	OpenOwnSpace func(context.Context, accounts.Caller, store.Organization, string) (store.Organization, error)
	// CloseOwnSpace deshace lo anterior (accounts.CloseOwnSpace).
	CloseOwnSpace func(context.Context, accounts.Caller, store.Organization) error
	MasterKey     []byte // 32 bytes: con ella se cifran el token y la llave de un envío
	Cloud         bool   // en la nube el nombre en jigd lleva la organización delante
	MaxRepoBytes  int64  // tope de la historia que se envía; 0: el del envío
	SSHDir        string // known_hosts de ssh, persistente; vacío: WorkDir/ssh
	KeyDir        string // dónde se escribe una llave mientras git la usa; vacío: la carpeta temporal del sistema
	// Quota aplica el límite de proyectos del plan (modo cloud). nil: nada se limita.
	Quota *quota.Service
	// Secrets mira la historia antes de encender el envío a un repositorio de fuera. nil: no se mira.
	Secrets *claves.Service
	// Copier pone las referencias automáticas y las propiedades de una plantilla en el proyecto creado desde ella. nil: no se
	// copian y se dice.
	Copier *copiarajustes.Service
	// Space aplica el tope de espacio del dueño a lo que escribe un proyecto nuevo. nil: nada se limita.
	Space         Space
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
	// TellPublic dice a jig al momento que el proyecto recién registrado es público (accounts.TellPublic).
	TellPublic func(ctx context.Context, jigdProject string)
	// AfterRegister se llama cuando un proyecto quedó registrado (por ejemplo, para poner al día su índice). Opcional.
	AfterRegister func(ctx context.Context, p store.Project)
	// EnqueuePushMirror pone en la cola un envío al repositorio externo, dentro de la transacción de quien lo pide.
	EnqueuePushMirror func(ctx context.Context, tx pgx.Tx, pushID uuid.UUID) error
	// OnPushPaused cuenta que un envío al repositorio externo se paró solo, con su motivo fijo. Opcional.
	OnPushPaused func(ctx context.Context, p store.Project, reason string)
	Now          func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- nombres ----

// CheckName valida un nombre y comprueba que está libre en la organización.
func (s *Service) CheckName(ctx context.Context, org store.Organization, raw string) error {
	_, _, err := s.checkFree(ctx, org, raw)
	return err
}

// Las respuestas a un nombre que no se puede usar no dicen qué lo ocupa: puede ser algo que quien pide no ve.
func unavailable() error {
	return textos.EntregaFFijo(conflict("%s", textos.EntregaFNombreNoDisponible.En(idioma.ES)), textos.EntregaFNombreNoDisponible)
}

func nameUnavailable(slug string, org store.Organization) error {
	return dichoF(func(ctx context.Context) string { return textos.EntregaFNombreNoDisponibleEn.T(ctx, slug, org.Name) }, conflict)
}

// jigTaken devuelve el nombre con el que jigd ya tiene un proyecto como jigdName ("" si está libre).
func (s *Service) jigTaken(ctx context.Context, jigdName string) (string, error) {
	names, err := s.JD.Projects(ctx)
	if err != nil {
		return "", fmt.Errorf("no se pudo preguntar a jigd por los nombres: %w", err) // idioma: no, error interno
	}
	for _, n := range names {
		if strings.EqualFold(n, jigdName) {
			return n, nil
		}
	}
	return "", nil
}

// checkFree valida el nombre y mira que esté libre en la organización (un proyecto, uno a medias o la dirección que dejó otro).
// Devuelve además el nombre en jig preferido: si lo usa otro, take elige uno distinto.
func (s *Service) checkFree(ctx context.Context, org store.Organization, raw string) (slug, jigdName string, err error) {
	if slug, err = ValidateName(raw); err != nil {
		return "", "", err
	}
	jigdName = JigdName(s.Cloud, org.Slug, slug)
	if taken, err := s.Q.SlugTaken(ctx, store.SlugTakenParams{OrgID: org.ID, Slug: slug}); err != nil {
		return "", "", err
	} else if taken {
		return "", "", nameUnavailable(slug, org)
	}
	if _, err := s.Q.GetProjectRedirect(ctx, store.GetProjectRedirectParams{OrgID: org.ID, Slug: slug}); err == nil {
		return "", "", nameUnavailable(slug, org)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	return slug, jigdName, nil
}

// take aparta el nombre y la plaza, con el nombre en jig que toque (reservas.TakeFree).
func (s *Service) take(ctx context.Context, r reservas.Request) (reservas.Reservation, error) {
	names, err := s.JD.Projects(ctx)
	if err != nil {
		return reservas.Reservation{}, fmt.Errorf("no se pudo preguntar a jigd por los nombres: %w", err) // idioma: no, error interno
	}
	return reservas.TakeFree(ctx, s.Pool, s.Quota, r, names)
}

func (s *Service) mayCreate(ctx context.Context, c accounts.Caller, org store.Organization) error {
	if authz.DiskFull() {
		return forbidden(authz.DiskFullMessage)
	}
	if s.Authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		return nil
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.OrgProjectCreate)}}.By(c.Actor)) // idioma: no (clave de auditoría)
	if d, err := s.Authz.Decide(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)); err == nil && d.Reason == authz.OwnersCreateProjectsReason {
		return textos.EntregaFCon(forbidden(textos.EntregaFSoloDuenosCrean.T(textos.EntregaAES(), org.Name)), func(ctx context.Context) string {
			return textos.EntregaFSoloDuenosCrean.T(ctx, org.Name)
		})
	}
	return textos.EntregaFCon(forbidden(textos.EntregaFCrearPideMantener.T(textos.EntregaAES(), org.Name)), func(ctx context.Context) string {
		return textos.EntregaFCrearPideMantener.T(ctx, org.Name)
	})
}

func checkVisibility(v string) error {
	switch v {
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
		return nil
	}
	return textos.EntregaFFijo(invalid("%s", textos.EntregaFVisibilidadEs.En(idioma.ES)), textos.EntregaFVisibilidadEs)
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
	ExplainIn(ctx context.Context, org, viewer uuid.UUID, need int64) string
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
		if msg := s.Space.ExplainIn(ctx, org, c.Actor.ID, 0); msg != "" && errors.As(err, &ae) {
			ae.Msg = msg
		}
		return err
	case errors.Is(err, espacio.ErrUnmeasured):
		return textos.EntregaFFijo(&Failure{Code: CodeJigd, Msg: textos.EntregaFEspacioSinJig.En(idioma.ES)}, textos.EntregaFEspacioSinJig)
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

// allowsVisibility es accounts.CheckOrgAllows, abriendo antes el espacio propio si es ahí donde se publica. Por eso se llama
// cuando ya está comprobado lo demás. unused deja el espacio como estaba: se llama si al final no se publicó nada en él.
func (s *Service) allowsVisibility(ctx context.Context, c accounts.Caller, org *store.Organization, visibility string) (unused func(), err error) {
	unused = func() {}
	if s.OpenOwnSpace != nil {
		out, err := s.OpenOwnSpace(ctx, c, *org, visibility)
		if err != nil {
			return unused, err
		}
		if was := *org; was.Private && !out.Private && s.CloseOwnSpace != nil {
			unused = func() {
				if err := s.CloseOwnSpace(context.WithoutCancel(ctx), c, out); err != nil {
					slog.WarnContext(ctx, "el espacio propio no volvió a privado", "org", out.Slug, "error", err)
				}
			}
		}
		*org = out
	}
	if err = accounts.CheckOrgAllows(*org, visibility); err == nil {
		err = accounts.CheckMemberVisibility(rls.WithOrg(ctx, org.ID), s.Q, c.Actor, org.ID, visibility)
	}
	if err != nil {
		unused()
	}
	return unused, err
}

// Create crea el proyecto en jigd con los archivos iniciales (un `@1`) y lo registra en jighub con quien lo crea como dueño (si
// es un agente, la persona que responde por él). Es la única vía: la web, la API y con ella el MCP y `jh`. Con un token pide
// `project.create`, nace privado si no se dice otra cosa y publicar pide además `project.visibility`.
func (s *Service) Create(ctx context.Context, c accounts.Caller, in NewProject) (store.Project, error) {
	may := s.mayCreate
	if c.Actor.Token != nil {
		may = s.mayCreateWithToken
	}
	if err := may(ctx, c, in.Org); err != nil {
		return store.Project{}, err
	}
	if c.Actor.Token != nil {
		if in.Visibility == "" { // no vale la que la organización propone en el formulario
			in.Visibility = authz.VisPrivate
		}
		if in.Visibility == authz.VisPublic {
			if err := s.publishWithToken(ctx, c, in.Org); err != nil {
				return store.Project{}, err
			}
		}
	}
	if in.Visibility == "" { // no se dijo: la de la organización, si tiene una
		def, err := accounts.DefaultVisibility(rls.WithOrg(ctx, in.Org.ID), s.Q, in.Org)
		if err != nil {
			return store.Project{}, err
		}
		// La que propone la organización se rebaja hasta lo que puede quien crea; la que se pide expresamente, se rechaza.
		if in.Visibility, err = accounts.ClampMemberVisibility(rls.WithOrg(ctx, in.Org.ID), s.Q, c.Actor, in.Org.ID, def); err != nil {
			return store.Project{}, err
		}
	}
	if err := checkVisibility(in.Visibility); err != nil {
		return store.Project{}, err
	}
	if err := accounts.CheckVisibilityRule(ctx, s.Q, in.Org.ID, in.Visibility); err != nil {
		return store.Project{}, err
	}
	// El formulario corre en mantenimiento (la organización se elige en él): desde aquí, solo la elegida.
	ctx = rls.WithOrg(ctx, in.Org.ID)
	slug, preferred, err := s.checkFree(ctx, in.Org, in.Name)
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
		return store.Project{}, textos.EntregaFFijo(invalid("%s", textos.EntregaFPlantillaNoExiste.En(idioma.ES)), textos.EntregaFPlantillaNoExiste)
	}
	in.Initial.Template = tpl.ID
	if !ValidLicense(in.Initial.License) {
		return store.Project{}, textos.EntregaFFijo(invalid("%s", textos.EntregaFLicenciaNoLista.En(idioma.ES)), textos.EntregaFLicenciaNoLista)
	}
	if err := s.Daily.Check(ctx, c.Actor.ID); err != nil {
		return store.Project{}, err
	}
	lang, asked := idioma.DeLaPeticion(ctx)
	filesFor := func(jigdName string) map[string]string {
		return in.Initial.Files(Names{Slug: slug, Jigd: jigdName, Title: title, Cloud: s.Cloud, Net: s.Remote != "", En: asked && lang == idioma.EN}, desc)
	}
	// El título, la descripción y el titular van dentro de esos archivos: una clave no entra en la historia. No hay confirmación:
	// en un nombre o una descripción no tiene sentido.
	for name, text := range filesFor(preferred) {
		if len(claves.Scan(name, []byte(text))) > 0 {
			return store.Project{}, textos.EntregaFFijo(invalid("%s", textos.EntregaFNombreConClave.En(idioma.ES)), textos.EntregaFNombreConClave)
		}
	}
	if err := s.room(ctx, c, in.Org.ID, 1); err != nil {
		return store.Project{}, err
	}
	unused, err := s.allowsVisibility(ctx, c, &in.Org, in.Visibility) // antes de que jig escriba nada
	if err != nil {
		return store.Project{}, err
	}
	published := false
	defer func() {
		if !published {
			unused()
		}
	}()
	// Primero la base y después jig: nombre y plaza quedan apartados antes de que exista nada en jig (internal/reservas).
	res, err := s.take(ctx, reservas.Request{Org: in.Org.ID, Slug: slug, JigdProject: preferred, By: c.Actor.ID})
	if errors.Is(err, reservas.ErrCooling) {
		return store.Project{}, conflict("%s", err)
	}
	if errors.Is(err, reservas.ErrTaken) {
		return store.Project{}, nameUnavailable(slug, in.Org)
	}
	if err != nil {
		return store.Project{}, s.quotaRefused(ctx, c, err)
	}
	jigdName := res.JigdProject
	files := filesFor(jigdName)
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
		return accounts.GrantAgentProject(ctx, q, c.Actor, p)
	})
	if err != nil {
		reservas.Abandon(ctx, s.Pool, res)
		var uf *accounts.Error
		if errors.As(err, &uf) {
			return store.Project{}, textos.EntregaFCon(fmt.Errorf("%w"+textos.EntregaFYaEnJig.T(textos.EntregaAES(), jigdName), err), func(ctx context.Context) string {
				return idioma.Mensaje(ctx, err) + textos.EntregaFYaEnJig.T(ctx, jigdName)
			})
		}
		return store.Project{}, err
	}
	s.registered(ctx, p)
	published = p.Visibility == authz.VisPublic
	if published { // crearlo público es publicar
		hechos.Anotar(ctx, s.Q, p, hechos.Visibility, c.Actor, map[string]any{"from": "", "to": p.Visibility})
		hechos.AvisarVisibilidad(ctx, s.Q, p, c.Actor, "")
	}
	return p, nil
}

// registered avisa de un proyecto recién registrado.
func (s *Service) registered(ctx context.Context, p store.Project) {
	if s.ConfirmClosed != nil && p.Visibility != authz.VisPublic {
		s.ConfirmClosed(ctx, p.JigdProject)
	}
	if s.TellPublic != nil && p.Visibility == authz.VisPublic {
		s.TellPublic(ctx, p.JigdProject)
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
		return true, unavailable()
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
			return true, unavailable()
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
// dueño y escribe la auditoría, todo en la transacción de q. La plaza de la cuota ya está tomada (reserva).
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
	if vis == authz.VisPublic { // por si se hizo privada mientras se creaba
		fresh, err := q.GetOrg(ctx, org.ID)
		if err != nil {
			return store.Project{}, err
		}
		if err := accounts.CheckOrgAllows(fresh, vis); err != nil {
			return store.Project{}, err
		}
	}
	// La regla de la organización pudo cambiar mientras jig escribía: lo que ya no admite nace privado.
	rules, err := accounts.RulesOfOrg(ctx, q, org.ID)
	if err != nil {
		return store.Project{}, err
	}
	if !accounts.VisibilityAllowed(rules, vis) || accounts.CheckInstanceVisibility(ctx, q, vis) != nil ||
		vis != authz.VisPrivate && accounts.CheckMemberVisibility(ctx, q, c.Actor, org.ID, vis) != nil {
		vis = authz.VisPrivate
	}
	p, err := q.AdoptOrCreateProject(ctx, store.AdoptOrCreateProjectParams{OrgID: org.ID, Slug: slug, Name: title, Description: desc, JigdProject: jigdName, Visibility: vis, CreatedBy: by})
	if errors.Is(err, pgx.ErrNoRows) || store.IsUnique(err) {
		return store.Project{}, nameUnavailable(slug, org)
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
		return textos.EntregaFCon(&Failure{Code: CodeJigd, Permanent: true, Msg: msg}, func(ctx context.Context) string {
			said, _ := filtro.RefusalIn(ctx, err)
			return said
		})
	}
	var je *jigd.Error
	switch {
	case errors.Is(err, jigd.ErrUnavailable):
		return textos.EntregaFFijo(&Failure{Code: CodeJigd, Msg: textos.EntregaFProyectoNoResponde.En(idioma.ES)}, textos.EntregaFProyectoNoResponde)
	case errors.As(err, &je) && je.Code == "Forbidden":
		slog.Error("crear proyecto: jigd no deja a jighub; el emisor necesita los alcances all:create y all:admin", "error", err)
		return textos.EntregaFFijo(&Failure{Code: CodeJigd, Permanent: true, Msg: textos.EntregaFSinPermisoCrear.En(idioma.ES)}, textos.EntregaFSinPermisoCrear)
	case errors.As(err, &je) && je.Code == "Conflict":
		return unavailable()
	case errors.As(err, &je) && (je.Code == "InvalidArgument" || je.Code == "NotFound" || je.Code == "BlockedPath" || je.Code == "CaseCollision"):
		return plainFailure(textos.EntregaFContenidoNo, true, err)
	}
	return plainFailure(textos.EntregaFNoCreado, false, err)
}

// plainFailure es un fallo de jig con lo que jig contó detrás, en el idioma de quien mira.
func plainFailure(head idioma.Texto, permanent bool, err error) error {
	say := func(ctx context.Context) string { return head.T(ctx) + jigd.PlainIn(ctx, err) }
	return textos.EntregaFCon(&Failure{Code: CodeJigd, Permanent: permanent, Msg: head.En(idioma.ES) + jigd.Plain(err)}, say)
}

// dichoF es invalid o conflict con la frase en los dos idiomas; Msg sigue en español.
func dichoF(f textos.EntregaAFrase, fail func(string, ...any) error) error {
	return textos.EntregaFCon(fail("%s", f.ES()), f)
}

// ---- token cifrado ----

// TokenKey es la clave con la que se cifran las credenciales de un envío, derivada de la maestra
// (internal/rotarsecreto la necesita para cambiarla).
func TokenKey(master []byte) []byte {
	sum := sha256.Sum256(append([]byte("jighub/importar/token/v1\x00"), master...))
	return sum[:]
}

func (s *Service) aead() (cipher.AEAD, error) { return tokenAEAD(s.MasterKey) }

func tokenAEAD(master []byte) (cipher.AEAD, error) {
	if len(master) != 32 {
		return nil, errors.New("falta la clave maestra (JIGHUB_SECRET_KEY)") // idioma: no, error del servidor
	}
	blk, err := aes.NewCipher(TokenKey(master))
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
	var b []byte
	var err error
	for _, master := range secretbox.Claves(s.MasterKey) { // la actual y, si se está rotando, la anterior
		g, e := tokenAEAD(master)
		if e != nil {
			return "", e
		}
		if len(sealed) < g.NonceSize() {
			return "", errors.New("token cifrado ilegible")
		}
		if b, err = g.Open(nil, sealed[:g.NonceSize()], sealed[g.NonceSize():], id[:]); err == nil {
			return string(b), nil
		}
	}
	return "", err
}

func cleanToken(t string) (string, error) {
	t, ok := secretbox.CleanToken(t)
	if !ok {
		return "", textos.EntregaFFijo(invalid("%s", textos.EntregaFTokenGitEspacios.En(idioma.ES)), textos.EntregaFTokenGitEspacios)
	}
	return t, nil
}
