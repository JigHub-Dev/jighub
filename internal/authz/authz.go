// Package authz decide qué puede hacer cada quien en jighub. Hay una sola puerta: Can(actor, acción, recurso).
//
// Todas las rutas web, la API y los tokens pasan por aquí; nadie compara roles por su cuenta.
//
// Roles (misma escala en la organización y en el proyecto): reader < contributor < maintainer < owner.
//
// Visibilidad de un proyecto:
//   - public: lo lee cualquiera, incluso sin cuenta; comentar y proponer pide cuenta.
//   - internal: lo lee toda la organización (cualquier rol); fuera de ella, nadie.
//   - private: solo quien tiene un rol en el proyecto (directo o por un equipo) y los dueños de la organización.
//
// El rol de una persona en la organización vale también como rol base en los proyectos públicos e internos de esa
// organización; en uno privado no cuenta (salvo el dueño de la organización, que es dueño de todo lo suyo).
// Las acciones que deciden sobre permisos (acceso, borrar, miembros, agentes, tokens) son de personas: un agente no las
// hace, tenga el rol que tenga. La excepción son las de TokenMarked (visibilidad, renombrar, archivar, invitaciones y
// otras): un agente las hace solo si una persona marcó ese permiso en su token y quien responde por él puede hacerlo ahora
// (marcados.go). Un agente nunca pasa del rol de su responsable. Un token solo puede lo que su titular puede Y lo que su
// alcance declara (permisos y, si los hay, proyectos concretos).
package authz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Role es un nivel de acceso.
type Role string

const (
	RoleNone        Role = ""
	RoleReader      Role = "reader"
	RoleContributor Role = "contributor"
	RoleMaintainer  Role = "maintainer"
	RoleOwner       Role = "owner"
)

// Roles lista los roles de menor a mayor.
var Roles = []Role{RoleReader, RoleContributor, RoleMaintainer, RoleOwner}

// Rank ordena los roles; 0 es «ninguno».
func (r Role) Rank() int {
	switch r {
	case RoleReader:
		return 1
	case RoleContributor:
		return 2
	case RoleMaintainer:
		return 3
	case RoleOwner:
		return 4
	}
	return 0
}

// AtLeast dice si r alcanza el rol min.
func (r Role) AtLeast(min Role) bool { return r.Rank() >= min.Rank() && r.Rank() > 0 }

// Valid dice si es uno de los cuatro roles.
func (r Role) Valid() bool { return r.Rank() > 0 }

// Label es el nombre que ve la persona, en español.
func (r Role) Label() string { return r.label().En(idioma.ES) }

// LabelIn es Label en el idioma de ctx.
func (r Role) LabelIn(ctx context.Context) string { return r.label().T(ctx) }

func (r Role) label() idioma.Texto {
	switch r {
	case RoleReader:
		return textos.OrgBRolLector
	case RoleContributor:
		return textos.OrgBRolContribuidor
	case RoleMaintainer:
		return textos.OrgBRolMantenedor
	case RoleOwner:
		return textos.OrgBRolDueno
	}
	return textos.OrgBRolSinAcceso
}

// Describe dice en una frase qué permite el rol (para los formularios), en español.
func (r Role) Describe() string {
	if r.Valid() {
		return r.describe().En(idioma.ES)
	}
	return ""
}

// DescribeIn es Describe en el idioma de ctx.
func (r Role) DescribeIn(ctx context.Context) string {
	if r.Valid() {
		return r.describe().T(ctx)
	}
	return ""
}

func (r Role) describe() idioma.Texto {
	switch r {
	case RoleReader:
		return textos.OrgBRolLectorQue
	case RoleContributor:
		return textos.OrgBRolContribuidorQue
	case RoleMaintainer:
		return textos.OrgBRolMantenedorQue
	case RoleOwner:
		return textos.OrgBRolDuenoQue
	}
	return idioma.Texto{}
}

// ParseRole valida un texto como rol.
func ParseRole(s string) (Role, error) {
	r := Role(strings.TrimSpace(s))
	if !r.Valid() {
		return RoleNone, fmt.Errorf("el rol %q no existe: usa reader, contributor, maintainer u owner", s) // idioma: no
	}
	return r, nil
}

// MaxRole devuelve el mayor de dos roles.
func MaxRole(a, b Role) Role {
	if b.Rank() > a.Rank() {
		return b
	}
	return a
}

// Visibility de un proyecto.
const (
	VisPrivate  = "private"
	VisInternal = "internal"
	VisPublic   = "public"
)

// VisibilityLabelIn es el nombre de la visibilidad que ve la persona, en el idioma de ctx.
func VisibilityLabelIn(ctx context.Context, v string) string { return visibilityLabel(v).T(ctx) }

func visibilityLabel(v string) idioma.Texto {
	switch v {
	case VisPublic:
		return textos.OrgBVisPublico
	case VisInternal:
		return textos.OrgBVisInterno
	}
	return textos.OrgBVisPrivado
}

// Action es algo que se puede hacer. Los nombres son estables: los usan los tokens, la API y la auditoría.
type Action string

const (
	ProjectRead    Action = "project.read"
	ProjectComment Action = "project.comment"
	ProjectPropose Action = "project.propose"
	ProjectLand    Action = "project.land"
	ProjectChecks  Action = "project.checks" // reportar estados de CI sobre un @N
	ProjectWiki    Action = "project.wiki"   // escribir en la wiki: no llega a jigd; en un token va con project.land
	ProjectDeploy  Action = "project.deploy" // apuntar despliegues (internal/deployments); no escribe en jig
	ProjectApprove Action = "project.approve"
	// ProjectSecurityReports: leer y escribir reportes de seguridad privados por la API. En un token no lo incluye ningún otro
	// permiso, y es solo de personas: un agente no lee un fallo sin publicar.
	ProjectSecurityReports Action = "project.security_reports"
	ProjectSettings        Action = "project.settings"
	ProjectAccess          Action = "project.access"
	ProjectVisibility      Action = "project.visibility" // quién ve el proyecto, y nada más: en un token, solo si una persona la marca (TokenMarked)
	// ProjectArchive (archivar, reabrir y decidir sobre el enlace con jig) y ProjectCredentials (tokens y llaves de los
	// espejos y el secreto de su webhook) son del dueño. Las credenciales no van en ningún token; archivar, solo en `jh`.
	ProjectArchive     Action = "project.archive"
	ProjectCredentials Action = "project.credentials"
	ProjectDelete      Action = "project.delete"
	// ProjectTasksRun: lanzar, repetir y cancelar tareas. En un token, solo `jh`.
	ProjectTasksRun Action = "project.tasks.run"
	// ProjectSite: encender, cambiar y apagar el sitio web. No es un permiso aparte de token: publica, así que lo da el de
	// publicar (project.visibility).
	ProjectSite Action = "project.site"
	// ProjectRename: cambiar la dirección del proyecto. Lo decide un dueño de la organización.
	ProjectRename Action = "project.rename"
	// ProjectExport: llevarse el proyecto entero en un archivo (internal/projectexport). En un token, solo `jh`.
	ProjectExport Action = "project.export"

	// Alcances propios de los paquetes (internal/packages). El rol que piden es el del proyecto del paquete.
	PackageRead    Action = "package.read"
	PackagePublish Action = "package.publish" // publicar, etiquetar y retirar

	// Llevarse o traer los issues de un proyecto por la API, en un archivo. Solo en un token personal (PersonalOnly): la web
	// no los usa, que pide project.settings y confirmar la identidad.
	IssuesExport Action = "issues.export"
	IssuesImport Action = "issues.import"

	OrgRead          Action = "org.read"
	OrgProjectCreate Action = "org.project.create"
	// ProjectCreate es crear un proyecto nuevo y vacío con un token: se concede aparte de org.project.create (crear.go).
	ProjectCreate  Action = "project.create"
	OrgTeamsManage Action = "org.teams.manage"
	// OrgTeamParticipate: lo que un miembro hace con su propia sesión sobre un equipo: pedir entrar, anular y, si es su
	// mantenedor, cambiar quién está (eso último lo comprueba además internal/accounts).
	OrgTeamParticipate Action = "org.team.participate"
	OrgMembersManage   Action = "org.members.manage"
	OrgSettings        Action = "org.settings"
	OrgAudit           Action = "org.audit.read"
	OrgAgentCreate     Action = "org.agent.create"
	OrgBillingRead     Action = "org.billing.read" // ver el plan, el uso y las facturas
	OrgBilling         Action = "org.billing"      // cambiar de plan, cancelar y elegir el método de pago de prueba
	OrgSecurity        Action = "org.security"     // la política «exigir 2FA o passkey»; no la frena la propia política (fuerte.go)

	// OrgWebhooks: los webhooks de la organización por la API, lo que en la web pide OrgSettings. Se marca aparte
	// (webhooks_org_marcado.go): reciben lo de todos los proyectos, también de los privados.
	OrgWebhooks Action = "org.webhooks"

	UserRead    Action = "user.read"
	UserReplies Action = "user.saved_replies" // leer y editar las respuestas guardadas propias (recurso: el propio usuario; solo personas)
	// Destacar, observar y seguir con la propia cuenta (recurso: el propio usuario). Observar es además solo de personas.
	UserCommunity Action = "user.community"
	// UserNotifications: marcar como leídos o hechos los avisos propios. Las personas y los agentes, cada cuenta solo los suyos (un
	// agente no toca los de su responsable). No lo implica ningún otro permiso.
	UserNotifications Action = "user.notifications"
	AgentCreate       Action = "agent.create" // un agente propio (recurso: el propio usuario)
	AgentManage       Action = "agent.manage" // perfil, tokens y baja de un agente (recurso: el agente)
	TokenManage       Action = "token.manage" // tokens propios (recurso: el propio usuario)
	InstanceRead      Action = "instance.admin"
)

// projectMin es el rol mínimo de cada acción de proyecto; humanOnly las reserva a personas.
var projectMin = map[Action]struct {
	role      Role
	humanOnly bool
	needsUser bool // pide cuenta aunque el proyecto sea público
	orgOwner  bool // lo decide un dueño de la organización: ser dueño del proyecto no basta
}{
	ProjectRead:            {role: RoleReader},
	ProjectWiki:            {role: RoleContributor, needsUser: true},
	ProjectComment:         {role: RoleReader, needsUser: true},
	ProjectPropose:         {role: RoleReader, needsUser: true},
	ProjectLand:            {role: RoleContributor, needsUser: true},
	ProjectChecks:          {role: RoleContributor, needsUser: true},
	ProjectDeploy:          {role: RoleContributor, needsUser: true},
	ProjectApprove:         {role: RoleMaintainer, needsUser: true},
	ProjectSecurityReports: {role: RoleReader, humanOnly: true, needsUser: true},
	ProjectSettings:        {role: RoleMaintainer, needsUser: true},
	ProjectAccess:          {role: RoleOwner, humanOnly: true, needsUser: true},
	ProjectVisibility:      {role: RoleOwner, humanOnly: true, needsUser: true},
	ProjectArchive:         {role: RoleOwner, humanOnly: true, needsUser: true},
	ProjectCredentials:     {role: RoleOwner, humanOnly: true, needsUser: true},
	ProjectDelete:          {role: RoleOwner, humanOnly: true, needsUser: true, orgOwner: true},
	ProjectExport:          {role: RoleOwner, humanOnly: true, needsUser: true},
	ProjectRename:          {role: RoleOwner, humanOnly: true, needsUser: true, orgOwner: true},
	ProjectTasksRun:        {role: RoleContributor, humanOnly: true, needsUser: true},
	ProjectSite:            {role: RoleMaintainer, needsUser: true},
	PackageRead:            {role: RoleReader},
	PackagePublish:         {role: RoleContributor, needsUser: true},
	// El mismo rol que project.settings, que es lo que pide la web; y solo una persona.
	IssuesExport: {role: RoleMaintainer, humanOnly: true, needsUser: true},
	IssuesImport: {role: RoleMaintainer, humanOnly: true, needsUser: true},
}

// orgMin es el rol mínimo en la organización de cada acción de organización.
var orgMin = map[Action]struct {
	role      Role
	humanOnly bool
}{
	OrgRead:            {role: RoleReader},
	OrgProjectCreate:   {role: RoleMaintainer},
	ProjectCreate:      {role: RoleMaintainer},
	OrgTeamsManage:     {role: RoleMaintainer, humanOnly: true},
	OrgTeamParticipate: {role: RoleReader, humanOnly: true},
	OrgMembersManage:   {role: RoleOwner, humanOnly: true},
	OrgSettings:        {role: RoleOwner, humanOnly: true},
	OrgWebhooks:        {role: RoleOwner, humanOnly: true},
	OrgAudit:           {role: RoleOwner, humanOnly: true},
	OrgAgentCreate:     {role: RoleMaintainer, humanOnly: true},
	OrgBillingRead:     {role: RoleMaintainer, humanOnly: true},
	OrgBilling:         {role: RoleOwner, humanOnly: true},
	OrgSecurity:        {role: RoleOwner, humanOnly: true},
}

// TokenGrantable son las acciones que un token puede llevar en su alcance. Las que deciden permisos, agentes y tokens
// quedan fuera: se hacen con la sesión de una persona.
var TokenGrantable = []Action{ProjectRead, ProjectComment, ProjectPropose, ProjectLand, ProjectChecks, ProjectDeploy, ProjectApprove, ProjectSettings, OrgProjectCreate, ProjectCreate, OrgRead, UserRead, UserReplies, UserCommunity, UserNotifications, PackageRead, PackagePublish}

// PersonalOnly son los permisos que solo puede llevar el token personal que su titular crea para sí. No van en TokenGrantable a
// propósito: de esa lista salen lo que pide una aplicación OAuth y lo que ofrecen sus metadatos, y estos no los trae ningún
// otro permiso ni alcance. Un agente, un trabajo de CI, una aplicación y /mcp no los tienen nunca.
var PersonalOnly = []Action{ProjectSecurityReports}

// TerminalOnly son los permisos que la sesión de `jh` puede llevar, si la persona los marca al aprobarla, y que ninguna
// aplicación de terceros lleva: por eso no van en TokenGrantable. Los de TokenMarked los admiten además otros tokens.
var TerminalOnly = []Action{ProjectVisibility, ProjectRename, ProjectArchive, ProjectExport, ProjectTasksRun,
	IssuesExport, IssuesImport, OrgCollections, UserProfile, OrgInvites, ProjectInvites, OrgProperties, AccountSessions, OrgTeams, OrgAnnounce}

// TokenMarked son los de TerminalOnly que también lleva un token personal o de agente, si la persona que responde por él los
// marca al crearlo, o un cliente MCP, si los marca al autorizarlo. A un agente no le basta su rol (nunca es dueño): decide además que quien responde por él pueda hacerlo.
var TokenMarked = []Action{ProjectVisibility, ProjectRename, ProjectArchive, OrgCollections, UserProfile, OrgInvites, ProjectInvites, OrgProperties,
	AccountSessions, OrgTeams, OrgAnnounce}

// IsTokenMarked dice si la acción está en TokenMarked.
func IsTokenMarked(a Action) bool { return slices.Contains(TokenMarked, a) }

// IsTerminalOnly dice si la acción está en TerminalOnly.
func IsTerminalOnly(a Action) bool { return slices.Contains(TerminalOnly, a) }

// IsPersonalOnly dice si la acción está en PersonalOnly.
func IsPersonalOnly(a Action) bool { return slices.Contains(PersonalOnly, a) }

// ActionLabel es la descripción corta de una acción de token, en español.
func ActionLabel(a Action) string {
	if t, ok := actionLabel(a); ok {
		return t.En(idioma.ES)
	}
	return sessionLabel(a)
}

// ActionLabelIn es ActionLabel en el idioma de ctx.
func ActionLabelIn(ctx context.Context, a Action) string {
	if t, ok := actionLabel(a); ok {
		return t.T(ctx)
	}
	return sessionLabelIn(ctx, a)
}

func actionLabel(a Action) (idioma.Texto, bool) {
	switch a {
	case OrgAccessReview:
		return textos.OrgBAccionRetirarSinUsar, true
	case OrgSecurityRead:
		return textos.OrgBAccionVerSeguridad, true
	case OrgAudit:
		return textos.OrgBAccionLeerAuditoria, true
	case OrgExport:
		return textos.OrgBAccionDescargarDatos, true
	case OrgAccessReport:
		return textos.OrgBAccionQuienPuedeOrgs, true
	case ProjectAccessReport:
		return textos.OrgBAccionQuienPuedeProyectos, true
	case OrgLeave:
		return textos.OrgBAccionSalirOrgs, true
	case ProjectLeave:
		return textos.OrgBAccionSalirProyectos, true
	case OrgIssueTypes:
		return textos.OrgBAccionTiposIssue, true
	case InstanceManage:
		return textos.OrgBAccionAdminInstalacion, true
	case OrgVisibility:
		return textos.OrgBAccionVisibilidadOrgs, true
	case ProjectTrunks:
		return textos.OrgBAccionTroncos, true
	case OrgOutsideRemove:
		return textos.OrgBAccionQuitarExternos, true
	case OrgProfile:
		return textos.OrgBAccionPaginaOrg, true
	case OrgProperties:
		return textos.OrgBAccionPropiedades, true
	case OrgAnnounce:
		return textos.OrgBAccionAvisoOrg, true
	case OrgTeams:
		return textos.OrgBAccionEquipos, true
	case ProjectImage:
		return textos.OrgBAccionImagenProyecto, true
	case OrgInvites:
		return textos.OrgBAccionInvitarOrgs, true
	case ProjectInvites:
		return textos.OrgBAccionInvitarProyectos, true
	case OrgCollections:
		return textos.OrgBAccionColecciones, true
	case UserProfile:
		return textos.OrgBAccionPerfil, true
	case AccountSessions:
		return textos.OrgBAccionSesiones, true
	case UserBlocks:
		return textos.OrgBAccionBloqueados, true
	case OrgCreate:
		return textos.OrgBAccionCrearOrgs, true
	case UserNotifySettings:
		return textos.OrgBAccionAvisosCorreo, true
	case ProjectRead:
		return textos.OrgBAccionLeerCodigo, true
	case PackageRead:
		return textos.OrgBAccionInstalarPaquetes, true
	case PackagePublish:
		return textos.OrgBAccionPublicarPaquetes, true
	case ProjectSecurityReports:
		return textos.OrgBAccionReportesSeguridad, true
	case ProjectComment:
		return textos.OrgBAccionComentar, true
	case ProjectPropose:
		return textos.OrgBAccionProponer, true
	case ProjectLand:
		return textos.OrgBAccionEntrar, true
	case ProjectChecks:
		return textos.OrgBAccionReportarCI, true
	case ProjectDeploy:
		return textos.OrgBAccionDespliegues, true
	case ProjectApprove:
		return textos.OrgBAccionAprobarZonas, true
	case ProjectSettings:
		return textos.OrgBAccionAjustarProyecto, true
	case ProjectVisibility:
		return textos.OrgBAccionPublicar, true
	case ProjectRename:
		return textos.OrgBAccionRenombrar, true
	case ProjectArchive:
		return textos.OrgBAccionArchivar, true
	case ProjectTasksRun:
		return textos.OrgBAccionTareas, true
	case OrgProjectCreate:
		return textos.OrgBAccionCrearProyectos, true
	case ProjectCreate:
		return textos.OrgBAccionCrearVacios, true
	case OrgRead:
		return textos.OrgBAccionVerOrg, true
	case UserRead:
		return textos.OrgBAccionVerPerfil, true
	case UserReplies:
		return textos.OrgBAccionRespuestas, true
	case UserCommunity:
		return textos.OrgBAccionDestacar, true
	case UserNotifications:
		return textos.OrgBAccionMarcarAvisos, true
	case IssuesExport:
		return textos.OrgBAccionExportarIssues, true
	case ProjectExport:
		return textos.OrgBAccionExportarProyecto, true
	case IssuesImport:
		return textos.OrgBAccionImportarIssues, true
	case ProjectSections:
		return textos.OrgBAccionSecciones, true
	case OrgDefaults:
		return textos.OrgBAccionPorOmision, true
	case OrgFreeze:
		return textos.OrgBAccionCongelar, true
	case OrgWebhooks:
		return textos.OrgBAccionWebhooks, true
	}
	return idioma.Texto{}, false
}

// IsTokenGrantable dice si una acción puede ir en un token.
func IsTokenGrantable(a Action) bool {
	for _, g := range TokenGrantable {
		if g == a {
			return true
		}
	}
	return false
}

// TokenScope es el alcance de un token: lo que declara, no lo que su titular puede (eso se intersecta al decidir).
type TokenScope struct {
	ID uuid.UUID
	// Grant, en el token de una aplicación, jh o jig, es su autorización: ID cambia cada vez que se renueva. Cero en un token
	// de la API.
	Grant       uuid.UUID
	Permissions map[Action]bool
	// ProjectIDs vacío (nil) significa «todos los proyectos a los que el titular tiene acceso».
	ProjectIDs map[uuid.UUID]bool
	// PerProject (tokens del registro de paquetes) reparte los permisos: en cada proyecto vale solo lo suyo, no la suma de
	// Permissions. nil: Permissions vale en todos.
	PerProject map[uuid.UUID]map[Action]bool
	// OrgIDs (solo tokens de aplicaciones OAuth) limita el token a esas organizaciones enteras, sumadas a ProjectIDs: un proyecto
	// vale si está en ProjectIDs o es de una de estas organizaciones. Con ambos vacíos el token vale en todo lo del titular.
	OrgIDs map[uuid.UUID]bool
	// DenyOrgs son organizaciones donde el token nunca vale: las que exigen aprobar aplicaciones y no aprobaron la de este token.
	DenyOrgs map[uuid.UUID]bool
	// Only (aplicaciones instaladas en una cuenta con proyectos elegidos) es un techo: el token no sale de estos proyectos, diga
	// lo que diga lo demás. nil: sin techo; vacío: ningún proyecto.
	Only map[uuid.UUID]bool
	// Ceilings son los techos de las aplicaciones instaladas en organizaciones: en esa organización, como mucho eso.
	Ceilings map[uuid.UUID]Ceiling
	// Issuer es quién emitió un token largo (uuid.Nil: ya no se sabe); nil en los demás tokens. Solo importa en el de un agente
	// de una organización (agentes.go).
	Issuer *uuid.UUID
	// Responsible, en el token de un agente, es quien responde por él: la auditoría lo apunta junto al agente.
	Responsible *uuid.UUID
	// DeployEnvironments limita en qué entornos puede apuntar y mover despliegues, por nombre; vacío: en todos. Solo resta.
	DeployEnvironments []string
	// Born y Expires son cuándo se emitió la credencial y cuándo vence: con ellos rige el tope de días de una organización o un
	// proyecto (reglas.go). Expires cero es un permiso que se renueva solo; Born cero, una credencial a la que no se aplica.
	Born, Expires time.Time
	// Pending es el alcance que se calcula al aprobar una máquina, antes de que exista la credencial: con él no se firma
	// nada, así que la autorización por SSO no lo mira (sso_tokens.go).
	Pending bool
}

// ReachesEnvironment dice si la credencial deja apuntar despliegues en ese entorno. Sin token (nil), sí.
func (t *TokenScope) ReachesEnvironment(name string) bool {
	return t == nil || len(t.DeployEnvironments) == 0 || slices.Contains(t.DeployEnvironments, name)
}

// Ceiling es lo más que un token puede en una organización.
type Ceiling struct {
	Permissions map[Action]bool
	Projects    map[uuid.UUID]bool // nil: todos los de la organización
	ScopesOnly  bool               // viene de una aprobación sin instalar: acota los permisos y no vuelve «limitado» el token
}

func (c Ceiling) allows(act Action, res Resource) bool {
	if !c.Permissions[act] {
		return false
	}
	switch {
	case c.Projects == nil:
		return true
	case res.Kind == KindProject:
		return c.Projects[res.ProjectID]
	default:
		return act == OrgRead
	}
}

// ProjectBounded dice si el token llega solo a algunos proyectos de org (o de cualquiera): no sirve para lo de la
// organización entera.
func (t *TokenScope) ProjectBounded(org uuid.UUID) bool {
	return t != nil && (len(t.ProjectIDs) > 0 || t.Only != nil || t.Ceilings[org].Projects != nil)
}

// ListsProjects dice si el token está limitado a una lista de proyectos (o de organizaciones enteras), por la vía que sea.
func (t *TokenScope) ListsProjects() bool {
	if t == nil {
		return false
	}
	for _, c := range t.Ceilings {
		if c.Projects != nil {
			return true
		}
	}
	return len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.Only != nil || t.PerProject != nil
}

// ReachesProject dice si el proyecto está en la lista del token, sin mirar permisos ni el papel del titular.
func (t *TokenScope) ReachesProject(org, project uuid.UUID) bool {
	if t == nil {
		return true
	}
	c := t.Ceilings[org]
	switch {
	case t.DenyOrgs[org], c.Projects != nil && !c.Projects[project]:
		return false
	case t.Only != nil && !t.Only[project], t.PerProject != nil && t.PerProject[project] == nil:
		return false
	}
	return len(t.ProjectIDs)+len(t.OrgIDs) == 0 || t.ProjectIDs[project] || t.OrgIDs[org]
}

// ReachesWholeOrg dice si el token llega a todos los proyectos de org, también a los que se creen después.
func (t *TokenScope) ReachesWholeOrg(org uuid.UUID) bool {
	if t == nil {
		return true
	}
	if t.DenyOrgs[org] || t.Only != nil || t.PerProject != nil || t.Ceilings[org].Projects != nil {
		return false
	}
	return len(t.ProjectIDs)+len(t.OrgIDs) == 0 || t.OrgIDs[org]
}

// AllowsOrg dice si el alcance del token cubre act en la organización, sin mirar el papel de su titular: es para escribir
// cosas propias sobre lo que se lee sin ser de ella. Sin token, sí.
func (t *TokenScope) AllowsOrg(act Action, org uuid.UUID) bool {
	return t == nil || tokenAllows(t, act, OrgRes(org))
}

// Limited dice si el token está acotado respecto de org: a unos proyectos u organizaciones, o por un techo de instalación.
func (t *TokenScope) Limited(org uuid.UUID) bool {
	if t == nil {
		return false
	}
	c, ok := t.Ceilings[org]
	capped := ok && !c.ScopesOnly
	return len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.Only != nil || capped || t.DenyOrgs[org]
}

// Actor es quien actúa: nadie (anónimo), una persona o un agente, con o sin token.
type Actor struct {
	ID       uuid.UUID // uuid.Nil es un anónimo
	Kind     string    // person o agent
	Handle   string
	Admin    bool // administrador de la instalación
	Disabled bool
	Token    *TokenScope
	// Unmarked: la cuenta administra la instalación y esta credencial no lo lleva. Aquí actúa como cualquiera.
	Unmarked bool
}

// NeedsAdminMark se añade a un «no» cuando quien pide tiene Actor.Unmarked.
var NeedsAdminMark = textos.OrgBFaltaMarcaAdmin.En(idioma.ES)

// Anonymous es quien no ha entrado.
func Anonymous() Actor { return Actor{} }

// ActorOf arma el actor de una cuenta (sesión web, sin token).
func ActorOf(u store.User) Actor {
	return Actor{ID: u.ID, Kind: u.Kind, Handle: u.Handle, Admin: u.IsInstanceAdmin, Disabled: u.DisabledAt.Valid || u.QuarantinedAt.Valid}
}

// IsAnonymous dice si no hay cuenta.
func (a Actor) IsAnonymous() bool { return a.ID == uuid.Nil }

// IsHuman dice si es una persona (no un agente).
func (a Actor) IsHuman() bool { return !a.IsAnonymous() && a.Kind != "agent" }

// WithToken devuelve el actor limitado por el alcance de un token. El cargo de quien administra la instalación solo pasa si
// el token lleva instance.manage, que se marca a propósito.
func (a Actor) WithToken(t TokenScope) Actor {
	if a.Admin && !t.Permissions[InstanceManage] {
		a.Admin, a.Unmarked = false, true
	}
	a.Token = &t
	return a
}

// Kind de recurso.
type Kind string

const (
	KindInstance Kind = "instance"
	KindOrg      Kind = "org"
	KindProject  Kind = "project"
	KindAgent    Kind = "agent"
	KindUser     Kind = "user"
)

// Resource es sobre qué se actúa. Los campos que ya se conocen evitan consultas; el resto se carga al decidir.
type Resource struct {
	Kind       Kind
	OrgID      uuid.UUID
	ProjectID  uuid.UUID
	Visibility string // del proyecto, si ya se leyó
	// Held: el proyecto de jig se volvió a crear por fuera y nadie ha decidido si es el mismo (accounts/identidad.go). Solo lo
	// ven sus dueños.
	Held   bool
	Closed bool // volvió algo eliminado con un respaldo (proyecto borrado del todo o cuarentena): nadie entra
	UserID uuid.UUID
	// Del agente (KindAgent): su responsable.
	ResponsibleUser uuid.UUID
	ResponsibleOrg  uuid.UUID
}

// ProjectRes es el recurso de un proyecto ya leído.
func ProjectRes(p store.Project) Resource {
	return Resource{Kind: KindProject, OrgID: p.OrgID, ProjectID: p.ID, Visibility: p.Visibility, Held: p.JigdDoubtMs != nil, Closed: p.RestoreClosedAt.Valid || p.QuarantinedAt.Valid}
}

// Hidden dice si el proyecto está apartado aunque su fila diga que es público: en duda, en cuarentena o cerrado al restaurar.
// No sale en ninguna lista, tarjeta ni recuento. La misma condición en SQL está en community/visibilidad.go (publicProject).
func Hidden(p store.Project) bool {
	return p.JigdDoubtMs != nil || p.QuarantinedAt.Valid || p.RestoreClosedAt.Valid
}

// OrgRes es el recurso de una organización.
func OrgRes(id uuid.UUID) Resource { return Resource{Kind: KindOrg, OrgID: id} }

// UserRes es el recurso de una cuenta (tokens y agentes propios).
func UserRes(id uuid.UUID) Resource { return Resource{Kind: KindUser, UserID: id} }

// AgentRes es el recurso de un agente ya leído.
func AgentRes(u store.User) Resource {
	r := Resource{Kind: KindAgent, UserID: u.ID}
	if u.ResponsibleUserID != nil {
		r.ResponsibleUser = *u.ResponsibleUserID
	}
	if u.ResponsibleOrgID != nil {
		r.ResponsibleOrg = *u.ResponsibleOrgID
	}
	return r
}

// Decision es el veredicto y su razón (la auditoría y los mensajes la usan).
type Decision struct {
	Allowed bool
	Reason  string
	Role    Role // rol efectivo sobre el proyecto o la organización, si se calculó
}

// ReasonLabelIn es una Decision.Reason de este archivo o CodeClosed en el idioma de ctx; la que no conoce vuelve como está.
func ReasonLabelIn(ctx context.Context, reason string) string {
	for _, t := range []idioma.Texto{
		textos.OrgBRazonDesactivada,
		textos.OrgBRazonRespaldo,
		textos.OrgBRazonCuenta,
		textos.OrgBRazonSoloPersona,
		textos.OrgBRazonSoloDuenoOrg,
		textos.OrgBRazonSinAccesoProyecto,
		textos.OrgBRazonNoEresOrg,
		textos.OrgBRazonSoloTuCuenta,
		textos.OrgBRazonLoDecidePersona,
		textos.OrgBRazonRespuestasPersona,
		textos.OrgBRazonNoResponsable,
		textos.OrgBRazonSoloAdministra,
		textos.OrgBRazonSoloAdministrador,
		textos.OrgBCodigoCerrado,
		textos.OrgGSoloDuenosCrean,
		textos.OrgGTokenSinSSO,
		textos.OrgERazonRedes,
	} {
		if reason == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	if rest, ok := strings.CutPrefix(reason, "hace falta el rol "); ok { // idioma: no
		if need, have, ok := strings.Cut(rest, " y el actual es "); ok { // idioma: no
			return textos.OrgBRazonFaltaRol.T(ctx, need, have)
		}
	}
	if rest, ok := strings.CutPrefix(reason, ceilingPrefix); ok {
		if top, need, ok := strings.Cut(rest, ceilingAsks); ok {
			return textos.OrgHTopeAgentesRazon.T(ctx, top, need)
		}
	}
	return reason
}

// Authorizer decide con los datos de la base.
type Authorizer struct {
	q store.Querier
}

// New crea el Authorizer.
func New(q store.Querier) *Authorizer { return &Authorizer{q: q} }

// Can es la única puerta de permisos. Un error de lectura niega y se anota: ante la duda, no.
func (a *Authorizer) Can(ctx context.Context, actor Actor, act Action, res Resource) bool {
	d, err := a.Decide(ctx, actor, act, res)
	if err != nil {
		slog.Error("authz: no se pudo decidir; se niega", "acción", act, "recurso", res.Kind, "error", err)
		return false
	}
	return d.Allowed
}

// Decide es Can con la razón. Devuelve error solo si falla la base.
func (a *Authorizer) Decide(ctx context.Context, actor Actor, act Action, res Resource) (Decision, error) {
	deny := func(why string) (Decision, error) { return Decision{Reason: why}, nil }
	if actor.Disabled {
		return deny(textos.OrgBRazonDesactivada.En(idioma.ES))
	}
	if res.Closed {
		return deny(textos.OrgBRazonRespaldo.En(idioma.ES))
	}
	a.juntar(ctx, actor, res) // lo que se pregunta abajo, leído de una vez (juntar.go)
	// Ver el perfil propio es como se pregunta si la cuenta sigue activa (cerrar la propia propuesta): no es de ninguna
	// organización, así que no se recorta. Las demás acciones sobre la cuenta (tokens, agentes, respuestas, comunidad), sí.
	ownProfile := act == UserRead && res.Kind == KindUser && res.UserID == actor.ID
	if actor.Token == nil && !ownProfile && Narrowed(ctx, actor.ID) { // sesión nacida del SSO de una organización (sesion_sso.go)
		org, err := a.resourceOrg(ctx, res)
		if err != nil {
			return Decision{}, err
		}
		if res.Kind == KindAgent {
			org = res.ResponsibleOrg
		}
		actor = seenFrom(ctx, actor, org)
	}
	// Redes de la organización (redes.go): fuera de ellas, quien tiene con qué entrar cuenta como nadie.
	outside := false
	if HasOrigin(ctx) && !actor.IsAnonymous() {
		org, err := a.resourceOrg(ctx, res)
		if err != nil {
			return Decision{}, err
		}
		if res.Kind == KindAgent {
			org = res.ResponsibleOrg
		}
		if actor, outside, err = a.fromNetwork(ctx, actor, org); err != nil {
			return Decision{}, err
		}
	}
	// Token que no vale en la organización, sin autorizar con SSO (sso_tokens.go) o recortado (recorte_tokens.go): allí
	// cuenta como nadie.
	unfit := ""
	if actor.Token != nil && !actor.IsAnonymous() {
		org, err := a.resourceOrg(ctx, res)
		if err != nil {
			return Decision{}, err
		}
		if res.Kind == KindAgent {
			org = res.ResponsibleOrg
		}
		if actor, unfit, err = a.credential(ctx, actor, org); err != nil {
			return Decision{}, err
		}
	}
	if actor.Token != nil && !tokenAllows(actor.Token, act, res) {
		return deny(outOfTokenScope)
	}
	if ok, err := a.Usable(ctx, actor); err != nil {
		return Decision{}, err
	} else if !ok {
		return deny(a.whyUnusable(ctx, actor))
	}
	if codeActions[act] && !actor.IsAnonymous() && CodeRestricted() {
		// No poder comprobarlo es un error, no un no: quien caduca o pausa con un no tiene que distinguirlos.
		if ok, err := reachJigd(ctx, a.q, actor); err != nil {
			return Decision{}, err
		} else if !ok {
			return deny(CodeClosed)
		}
	}
	if act != OrgSecurity && !actor.IsAnonymous() {
		org, err := a.resourceOrg(ctx, res)
		if err != nil {
			return Decision{}, err
		}
		project := uuid.Nil
		if res.Kind == KindProject {
			project = res.ProjectID
		}
		if why, err := a.shut(ctx, actor, org, project); err != nil {
			return Decision{}, err
		} else if why != "" {
			return deny(why)
		}
	}
	d, err := a.decide(ctx, actor, act, res)
	if err != nil {
		return Decision{}, err
	}
	if d.Allowed { // privilegios de los miembros (privilegios.go)
		if why, err := a.createPolicy(ctx, actor, act, res); err != nil || why != "" {
			return Decision{Reason: why}, err
		}
	}
	if outside && !d.Allowed {
		d.Reason = NetworkBlocked
	}
	if unfit != "" && !d.Allowed {
		d.Reason = unfit
	}
	return d, nil
}

func tokenAllows(t *TokenScope, act Action, res Resource) bool {
	if act == ProjectWiki { // no es un permiso aparte de token: lo da el de escribir en el proyecto
		act = ProjectLand
	}
	if act == ProjectSite { // ídem: publica, así que lo da el permiso de publicar
		act = ProjectVisibility
	}
	// Quien puede leer el código o publicar paquetes puede instalarlos. Publicar pide su propio alcance: ni `project.land` sirve.
	perms := t.Permissions
	if t.PerProject != nil && res.Kind == KindProject {
		perms = t.PerProject[res.ProjectID]
	}
	implied := act == PackageRead && (perms[ProjectRead] || perms[PackagePublish])
	if !perms[act] && !implied {
		return false
	}
	// Crear no es de ningún proyecto: un token limitado a unos, por la vía que sea, no crea.
	if act == ProjectCreate && (len(t.ProjectIDs) > 0 || t.PerProject != nil || t.Only != nil) {
		return false
	}
	if res.OrgID != uuid.Nil {
		if t.DenyOrgs[res.OrgID] {
			return false
		}
		if c, ok := t.Ceilings[res.OrgID]; ok && !c.allows(act, res) {
			return false
		}
	}
	if t.Only != nil {
		switch {
		case res.Kind == KindProject:
			if !t.Only[res.ProjectID] {
				return false
			}
		case res.Kind == KindOrg:
			return false
		case act != UserRead && act != UserReplies && act != UserCommunity && act != UserNotifications:
			return false
		}
	}
	if len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 {
		switch {
		case res.Kind == KindProject:
			return t.ProjectIDs[res.ProjectID] || t.OrgIDs[res.OrgID]
		case res.Kind == KindOrg:
			return t.OrgIDs[res.OrgID]
		case act == UserRead || act == UserReplies || act == UserCommunity || act == UserNotifications || act == UserProfile:
			return true
		default:
			return false
		}
	}
	return true
}

func (a *Authorizer) decide(ctx context.Context, actor Actor, act Action, res Resource) (Decision, error) {
	allow := func(why string, r Role) (Decision, error) { return Decision{Allowed: true, Reason: why, Role: r}, nil }
	deny := func(why string) (Decision, error) { return Decision{Reason: why}, nil }

	if rule, ok := projectMin[act]; ok {
		if res.Kind != KindProject {
			return Decision{}, fmt.Errorf("la acción %s pide un proyecto", act) // idioma: no
		}
		if rule.needsUser && actor.IsAnonymous() {
			return deny(textos.OrgBRazonCuenta.En(idioma.ES))
		}
		if rule.humanOnly && !actor.IsHuman() {
			if actor.Token != nil && IsTokenMarked(act) {
				return a.agentMarked(ctx, actor, act, res)
			}
			return deny(textos.OrgBRazonSoloPersona.En(idioma.ES))
		}
		if rule.orgOwner {
			org, err := a.OrgRole(ctx, actor, res.OrgID)
			if err != nil {
				return Decision{}, err
			}
			if !org.AtLeast(RoleOwner) {
				return deny(textos.OrgBRazonSoloDuenoOrg.En(idioma.ES))
			}
		}
		role, err := a.ProjectRole(ctx, actor, res)
		if err != nil {
			return Decision{}, err
		}
		if role.AtLeast(rule.role) {
			return allow("rol "+string(role), role)
		}
		if role == RoleNone {
			return deny(textos.OrgBRazonSinAccesoProyecto.En(idioma.ES))
		}
		if why, err := a.aboveCeiling(ctx, actor, res, rule.role); err != nil || why != "" { // ni un rol propio lo pasa
			return Decision{Reason: why}, err
		}
		// El único sitio donde un rol propio suma permisos (roles_propios.go).
		if extra, err := a.fromCustomRole(ctx, actor, act, res); err != nil {
			return Decision{}, err
		} else if extra {
			return allow("rol propio sobre "+string(role), role)
		}
		return deny(fmt.Sprintf("hace falta el rol %s y el actual es %s", rule.role, role)) // idioma: no
	}
	if act == ProjectCreate && actor.Kind == "agent" && res.Kind == KindOrg {
		if why, err := a.aboveCeiling(ctx, actor, res, orgMin[ProjectCreate].role); err != nil || why != "" {
			return Decision{Reason: why}, err
		}
		return a.agentMayCreate(ctx, actor, res)
	}
	if rule, ok := orgMin[act]; ok {
		if res.Kind != KindOrg {
			return Decision{}, fmt.Errorf("la acción %s pide una organización", act) // idioma: no
		}
		if actor.IsAnonymous() {
			return deny(textos.OrgBRazonCuenta.En(idioma.ES))
		}
		if rule.humanOnly && !actor.IsHuman() {
			if IsTokenMarked(act) && actor.Token != nil {
				return a.agentMarked(ctx, actor, act, res)
			}
			return deny(textos.OrgBRazonSoloPersona.En(idioma.ES))
		}
		role, err := a.OrgRole(ctx, actor, res.OrgID)
		if err != nil {
			return Decision{}, err
		}
		if role.AtLeast(rule.role) {
			return allow("rol "+string(role), role)
		}
		if role == RoleNone {
			return deny(textos.OrgBRazonNoEresOrg.En(idioma.ES))
		}
		if why, err := a.aboveCeiling(ctx, actor, res, rule.role); err != nil || why != "" {
			return Decision{Reason: why}, err
		}
		// Un cargo suma lo suyo sin cambiar el rol (cargos.go).
		if extra, err := a.fromDuty(ctx, actor, act, res); err != nil {
			return Decision{}, err
		} else if extra {
			return allow("cargo en la organización", role) // idioma: no
		}
		return deny(fmt.Sprintf("hace falta el rol %s y el actual es %s", rule.role, role)) // idioma: no
	}
	switch act {
	case UserRead:
		if actor.IsAnonymous() {
			return deny(textos.OrgBRazonCuenta.En(idioma.ES))
		}
		return allow("perfil propio", RoleNone)
	case UserCommunity, UserNotifications, UserProfile, AccountSessions:
		if actor.IsAnonymous() {
			return deny(textos.OrgBRazonCuenta.En(idioma.ES))
		}
		if res.Kind != KindUser || res.UserID != actor.ID {
			return deny(textos.OrgBRazonSoloTuCuenta.En(idioma.ES))
		}
		return allow("cuenta propia", RoleNone)
	case UserBlocks, UserNotifySettings, OrgCreate:
		if actor.IsAnonymous() || !actor.IsHuman() {
			return deny(textos.OrgBRazonLoDecidePersona.En(idioma.ES))
		}
		if res.Kind != KindUser || res.UserID != actor.ID {
			return deny(textos.OrgBRazonSoloTuCuenta.En(idioma.ES))
		}
		return allow("cuenta propia", RoleNone)
	case UserReplies:
		if actor.IsAnonymous() || !actor.IsHuman() {
			return deny(textos.OrgBRazonRespuestasPersona.En(idioma.ES))
		}
		if res.Kind != KindUser || res.UserID != actor.ID {
			return deny(textos.OrgBRazonSoloTuCuenta.En(idioma.ES))
		}
		return allow("cuenta propia", RoleNone)
	case AgentCreate, TokenManage:
		if actor.IsAnonymous() || !actor.IsHuman() {
			return deny(textos.OrgBRazonSoloPersona.En(idioma.ES))
		}
		if res.Kind != KindUser || (res.UserID != actor.ID && !actor.Admin) {
			return deny(textos.OrgBRazonSoloTuCuenta.En(idioma.ES))
		}
		return allow("cuenta propia", RoleNone)
	case AgentManage:
		if res.Kind != KindAgent {
			return Decision{}, fmt.Errorf("la acción %s pide un agente", act) // idioma: no
		}
		if !actor.IsHuman() {
			return deny(textos.OrgBRazonSoloPersona.En(idioma.ES))
		}
		if actor.Admin {
			return allow("administrador de la instalación", RoleOwner) // idioma: no
		}
		if res.ResponsibleUser != uuid.Nil && res.ResponsibleUser == actor.ID {
			return allow("es su responsable", RoleOwner) // idioma: no
		}
		if res.ResponsibleOrg != uuid.Nil {
			role, err := a.OrgRole(ctx, actor, res.ResponsibleOrg)
			if err != nil {
				return Decision{}, err
			}
			if role.AtLeast(RoleMaintainer) {
				return allow("mantenedor del responsable", role) // idioma: no
			}
		}
		return deny(textos.OrgBRazonNoResponsable.En(idioma.ES))
	case InstanceManage:
		if actor.Admin && actor.IsHuman() && res.Kind == KindUser && res.UserID == actor.ID {
			return allow("administra la instalación", RoleOwner) // idioma: no
		}
		return deny(textos.OrgBRazonSoloAdministra.En(idioma.ES))
	case InstanceRead:
		if actor.Admin {
			return allow("administrador de la instalación", RoleOwner) // idioma: no
		}
		return deny(textos.OrgBRazonSoloAdministrador.En(idioma.ES))
	}
	return Decision{}, fmt.Errorf("acción desconocida %q", act) // idioma: no
}

// OrgRole es el rol de un actor en una organización (RoleNone si no es de ella). El administrador de la instalación
// cuenta como dueño. Un agente no pasa del rol de la persona que responde por él (agentes.go).
func (a *Authorizer) OrgRole(ctx context.Context, actor Actor, org uuid.UUID) (Role, error) {
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return RoleNone, err
	}
	role, err := a.ownOrgRole(ctx, actor, org)
	if err != nil || role == RoleNone {
		return role, err
	}
	if s.sponsor != nil {
		top, err := a.ownOrgRole(ctx, *s.sponsor, org)
		if err != nil {
			return RoleNone, err
		}
		role = minRole(role, top)
	}
	return a.capAgent(ctx, actor, org, role)
}

// ownOrgRole es el rol que la cuenta tiene por sí misma, sin mirar quién responde por ella.
func (a *Authorizer) ownOrgRole(ctx context.Context, actor Actor, org uuid.UUID) (Role, error) {
	actor, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil {
		actor, _, err = a.fromCredential(ctx, actor, org)
	}
	if err != nil || actor.IsAnonymous() {
		return RoleNone, err
	}
	if actor.Admin {
		return RoleOwner, nil
	}
	r, err := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RoleNone, nil
	}
	if err != nil {
		return RoleNone, err
	}
	return Role(r), nil
}

// ProjectRole es el rol efectivo de un actor en un proyecto: el mayor entre el acceso directo, el de sus equipos, el
// rol base de la organización (si el proyecto no es privado) y el piso de lector que da la visibilidad. No mira el alcance
// del token. Un agente no pasa del rol de la persona que responde por él (agentes.go).
func (a *Authorizer) ProjectRole(ctx context.Context, actor Actor, res Resource) (Role, error) {
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return RoleNone, err
	}
	role, err := a.ownProjectRole(ctx, actor, res)
	if err != nil || role == RoleNone {
		return role, err
	}
	if s.sponsor != nil {
		top, err := a.ownProjectRole(ctx, *s.sponsor, res)
		if err != nil {
			return RoleNone, err
		}
		role = minRole(role, top)
	}
	if actor.Kind != "agent" || actor.Token == nil {
		return role, nil
	}
	org, err := a.resourceOrg(ctx, res)
	if err != nil {
		return RoleNone, err
	}
	return a.capAgent(ctx, actor, org, role)
}

// HasRole dice si el actor tiene un rol asignado en el proyecto (directo, de equipo o el base de la organización). El piso
// de lector que da un proyecto público no cuenta.
func (a *Authorizer) HasRole(ctx context.Context, actor Actor, res Resource) (bool, error) {
	if res.Visibility == VisPublic {
		res.Visibility = VisInternal // los mismos roles, sin el piso de lector
	}
	r, err := a.ProjectRole(ctx, actor, res)
	return r != RoleNone, err
}

// ownProjectRole es el rol que la cuenta tiene por sí misma, sin mirar quién responde por ella.
func (a *Authorizer) ownProjectRole(ctx context.Context, actor Actor, res Resource) (Role, error) {
	vis := res.Visibility
	org := res.OrgID
	held := res.Held
	if res.Closed {
		return RoleNone, nil
	}
	if vis == "" || org == uuid.Nil {
		p, err := a.q.GetProjectByID(ctx, res.ProjectID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return RoleNone, nil
			}
			return RoleNone, err
		}
		if p.RestoreClosedAt.Valid {
			return RoleNone, nil
		}
		if p.QuarantinedAt.Valid {
			return RoleNone, nil
		}
		vis, org, held = p.Visibility, p.OrgID, p.JigdDoubtMs != nil
	}
	if held {
		vis = VisPrivate
	}
	best := RoleNone
	if vis == VisPublic {
		best = RoleReader
	}
	actor, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil {
		actor, _, err = a.fromCredential(ctx, actor, org)
	}
	if err != nil {
		return RoleNone, err
	}
	if actor.IsAnonymous() {
		return best, nil
	}
	orgRole, err := a.ownOrgRole(ctx, actor, org)
	if err != nil {
		return RoleNone, err
	}
	if orgRole == RoleOwner {
		return RoleOwner, nil
	}
	if vis != VisPrivate && orgRole != RoleNone {
		priv, err := PrivilegesOf(ctx, a.q, org) // permiso base de los miembros (privilegios.go)
		if err != nil {
			return RoleNone, err
		}
		best = MaxRole(best, BaseRole(priv, orgRole))
	}
	roles, err := a.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: res.ProjectID, UserID: &actor.ID})
	if err != nil {
		return RoleNone, err
	}
	for _, r := range roles {
		best = MaxRole(best, Role(r))
	}
	if held && best != RoleOwner {
		return RoleNone, nil
	}
	return best, nil
}

// CanGrant dice si el actor puede dar `role` a `target` en el proyecto. El dueño del proyecto da cualquiera; el
// responsable de un agente (persona) puede darle a su agente hasta el rol que él mismo tiene.
func (a *Authorizer) CanGrant(ctx context.Context, actor Actor, project store.Project, target store.User, role Role) bool {
	if !role.Valid() {
		return false
	}
	res := ProjectRes(project)
	if a.Can(ctx, actor, ProjectAccess, res) {
		return true
	}
	if target.Kind != "agent" || target.ResponsibleUserID == nil || *target.ResponsibleUserID != actor.ID || !actor.IsHuman() {
		return false
	}
	if actor.Token != nil {
		return false
	}
	mine, err := a.ProjectRole(ctx, actor, res)
	return err == nil && mine.AtLeast(RoleContributor) && mine.AtLeast(role)
}

// VisibleProjects lista los proyectos que al actor le salen en sus pantallas y en la API: los que lee por un rol suyo o porque
// su visibilidad lo permite. Administrar la instalación no mete lo ajeno en las listas (ReadableProjects).
func (a *Authorizer) VisibleProjects(ctx context.Context, actor Actor) ([]store.Project, error) {
	return a.projects(ctx, actor, false)
}

// ReadableProjects es todo lo que el actor puede leer, también lo que alcanza por administrar la instalación; coincide con
// Can(ProjectRead) proyecto por proyecto. Para decidir alcances y para lo que alguien abrió a propósito, no para listar.
func (a *Authorizer) ReadableProjects(ctx context.Context, actor Actor) ([]store.Project, error) {
	return a.projects(ctx, actor, true)
}

func (a *Authorizer) projects(ctx context.Context, actor Actor, all bool) ([]store.Project, error) {
	if actor.Disabled {
		return nil, nil
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return nil, err
	}
	var rows []store.Project
	switch {
	case actor.IsAnonymous():
		rows, err = a.q.ListPublicProjects(ctx)
	case actor.Admin && all:
		rows, err = a.q.ListAllProjects(ctx)
	default:
		rows, err = a.q.ListProjectsVisibleTo(ctx, actor.ID)
	}
	if err != nil {
		return nil, err
	}
	return a.narrowVisible(ctx, actor, s, rows, &visibility{blocked: map[uuid.UUID]bool{}})
}

// VisibleAmong es VisibleProjects limitado a esos proyectos: las mismas reglas sin cargar la lista entera ni preguntar uno por
// uno. En modo cloud, ctx tiene que ver las organizaciones de todos (rls).
func (a *Authorizer) VisibleAmong(ctx context.Context, actor Actor, ids []uuid.UUID) ([]store.Project, error) {
	return a.among(ctx, actor, ids, false)
}

// ReadableAmong es ReadableProjects limitado a esos proyectos.
func (a *Authorizer) ReadableAmong(ctx context.Context, actor Actor, ids []uuid.UUID) ([]store.Project, error) {
	return a.among(ctx, actor, ids, true)
}

// VisibleWithActivity es VisibleAmong de los proyectos donde una cuenta dejó algo (su perfil), en una sola consulta: of dice
// de qué cuenta; quién mira lo pone actor.
func (a *Authorizer) VisibleWithActivity(ctx context.Context, actor Actor, of store.ListProjectsVisibleWithActivityParams) ([]store.Project, error) {
	if actor.Disabled {
		return nil, nil
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return nil, err
	}
	of.UserID = actor.ID
	rows, err := a.q.ListProjectsVisibleWithActivity(ctx, of)
	if err != nil {
		return nil, err
	}
	return a.narrowVisible(ctx, actor, s, rows, &visibility{blocked: map[uuid.UUID]bool{}})
}

func (a *Authorizer) among(ctx context.Context, actor Actor, ids []uuid.UUID, all bool) ([]store.Project, error) {
	if actor.Disabled || len(ids) == 0 {
		return nil, nil
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return nil, err
	}
	rows, err := a.q.ListProjectsVisibleAmong(ctx, store.ListProjectsVisibleAmongParams{Ids: ids, Everyone: all && actor.Admin && !actor.IsAnonymous(), UserID: actor.ID})
	if err != nil {
		return nil, err
	}
	return a.narrowVisible(ctx, actor, s, rows, &visibility{blocked: map[uuid.UUID]bool{}})
}

// pageBatch es cuántos proyectos se leen de una vez al armar una página.
const pageBatch = 200

// VisibleProjectsPage es VisibleProjects de a páginas: los primeros limit que van después de (afterOrg, afterSlug), en orden de
// organización y proyecto. Lee de la base por tandas y no carga la lista entera (salvo, para un agente, la de su responsable).
func (a *Authorizer) VisibleProjectsPage(ctx context.Context, actor Actor, afterOrg, afterSlug string, limit int) ([]store.Project, error) {
	out, _, err := a.VisibleProjectsPageCut(ctx, actor, afterOrg, afterSlug, limit)
	return out, err
}

// VisibleProjectsPageCut es VisibleProjectsPage diciendo además de qué organizaciones dejó algo fuera (Cortadas), de lo que ya
// se miró para filtrar.
func (a *Authorizer) VisibleProjectsPageCut(ctx context.Context, actor Actor, afterOrg, afterSlug string, limit int) ([]store.Project, Cortadas, error) {
	var cut Cortadas
	if actor.Disabled {
		return nil, cut, nil
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return nil, cut, err
	}
	var out []store.Project
	seen := &visibility{blocked: map[uuid.UUID]bool{}}
	nombrables := func(orgs []uuid.UUID) []uuid.UUID {
		return slices.DeleteFunc(orgs, func(org uuid.UUID) bool { return !seNombra(actor, ProjectRead, org) })
	}
	done := func() ([]store.Project, Cortadas, error) {
		return out, Cortadas{SSO: nombrables(seen.cut.SSO), DosPasos: nombrables(seen.cut.DosPasos)}, nil
	}
	for {
		var rows []store.Project
		switch {
		case actor.IsAnonymous():
			rows, err = a.q.PagePublicProjects(ctx, store.PagePublicProjectsParams{AfterOrg: afterOrg, AfterSlug: afterSlug, MaxRows: pageBatch})
		default:
			rows, err = a.q.PageProjectsVisibleTo(ctx, store.PageProjectsVisibleToParams{AfterOrg: afterOrg, AfterSlug: afterSlug, UserID: actor.ID, MaxRows: pageBatch})
		}
		if err != nil {
			return nil, cut, err
		}
		kept, err := a.narrowVisible(ctx, actor, s, rows, seen)
		if err != nil {
			return nil, cut, err
		}
		out = append(out, kept...)
		if len(out) >= limit {
			out = out[:limit]
			return done()
		}
		if len(rows) < pageBatch {
			return done()
		}
		last := rows[len(rows)-1]
		org, err := a.q.GetOrg(ctx, last.OrgID)
		if err != nil {
			return nil, cut, err
		}
		afterOrg, afterSlug = org.Slug, last.Slug
	}
}

// visibility es lo que ya se averiguó al filtrar, para no repetirlo en cada tanda.
type visibility struct {
	blocked map[uuid.UUID]bool // organizaciones que exigen algo que el actor no tiene
	shut    map[uuid.UUID]bool // organizaciones que exigen SSO y no autorizaron este token
	sponsor map[uuid.UUID]bool // lo que ve quien responde por el agente
	cut     Cortadas
}

// narrowVisible quita de lo que la base da por visible lo que además niegan las políticas, el responsable y el token.
func (a *Authorizer) narrowVisible(ctx context.Context, actor Actor, s standing, rows []store.Project, v *visibility) ([]store.Project, error) {
	var err error
	// En duda no sale en ninguna lista: ni en búsquedas ni en tokens ni en lo que jighub guardó leído de jig. Sus dueños entran
	// por su dirección, a decidir. Tampoco lo que está en cuarentena o cerrado al restaurar.
	if slices.ContainsFunc(rows, Hidden) {
		rows = slices.DeleteFunc(slices.Clone(rows), Hidden)
	}
	if Narrowed(ctx, actor.ID) && actor.Token == nil { // sesión de una organización: de las demás, solo lo que ve cualquiera
		rows = slices.DeleteFunc(slices.Clone(rows), func(p store.Project) bool {
			return p.Visibility != VisPublic && seenFrom(ctx, actor, p.OrgID).IsAnonymous()
		})
	}
	// Lo que preguntan los dos filtros siguientes, en una ida (juntar.go).
	a.juntarListas(ctx, actor, s.sponsor, rows, v)
	if HasOrigin(ctx) && !actor.IsAnonymous() { // redes de la organización: de fuera, solo lo que ve cualquiera
		kept := rows[:0:0]
		for _, p := range rows {
			if p.Visibility != VisPublic {
				_, outside, err := a.fromNetwork(ctx, actor, p.OrgID)
				if err != nil {
					return nil, err
				}
				if outside {
					continue
				}
			}
			kept = append(kept, p)
		}
		rows = kept
	}
	if actor.Token != nil && !actor.IsAnonymous() { // token sin autorizar con SSO: de esas organizaciones, solo lo público
		if v.shut == nil {
			v.shut = map[uuid.UUID]bool{}
		}
		kept := rows[:0:0]
		for _, p := range rows {
			if p.Visibility != VisPublic {
				shut, seen := v.shut[p.OrgID]
				if !seen {
					var why string
					if _, why, err = a.credential(ctx, actor, p.OrgID); err != nil {
						return nil, err
					}
					shut = why != ""
					v.shut[p.OrgID] = shut
					if why == SSOTokenUnauthorized {
						v.cut.SSO = append(v.cut.SSO, p.OrgID)
					}
				}
				if shut {
					continue
				}
			}
			kept = append(kept, p)
		}
		rows = kept
	}
	if !actor.IsAnonymous() { // política «exigir 2FA o passkey»: lo de esas organizaciones no se ve (ver fuerte.go)
		blocked := v.blocked
		kept := rows[:0:0]
		for _, p := range rows {
			b, seen := blocked[p.OrgID]
			if !seen {
				if b, err = a.StrongAuthBlocked(ctx, actor, p.OrgID); err != nil {
					return nil, err
				}
				if b {
					v.cut.DosPasos = append(v.cut.DosPasos, p.OrgID)
				}
				if !b {
					if b, err = a.SSOBlocked(ctx, actor, p.OrgID); err != nil { // política «exigir SSO» (ver sso.go)
						return nil, err
					}
				}
				if !b {
					if b, err = a.SessionTooOld(ctx, actor, p.OrgID); err != nil { // duración de la sesión (duracion_sesion.go)
						return nil, err
					}
				}
				blocked[p.OrgID] = b
			}
			if !b {
				kept = append(kept, p)
			}
		}
		rows = kept
	}
	if s.sponsor != nil { // un agente no ve lo que no ve la persona que responde por él
		if v.sponsor == nil {
			theirs, err := a.ReadableProjects(ctx, *s.sponsor)
			if err != nil {
				return nil, err
			}
			v.sponsor = make(map[uuid.UUID]bool, len(theirs))
			for _, p := range theirs {
				v.sponsor[p.ID] = true
			}
		}
		kept := rows[:0:0]
		for _, p := range rows {
			if v.sponsor[p.ID] {
				kept = append(kept, p)
			}
		}
		rows = kept
	}
	if actor.Token == nil {
		return rows, nil
	}
	out := rows[:0:0]
	for _, p := range rows {
		if tokenAllows(actor.Token, ProjectRead, ProjectRes(p)) {
			out = append(out, p)
		}
	}
	return a.withinDays(ctx, actor.Token, out)
}

// Member dice si el actor es miembro de un proyecto: puede leerlo y además tiene un permiso propio sobre él, sea un rol en su
// organización o un acceso directo o por equipo (un colaborador de solo lectura cuenta). El piso de lector que da la visibilidad
// pública no cuenta, ni tener cuenta: lo que es «de los miembros» se esconde a quien no lo es.
func (a *Authorizer) Member(ctx context.Context, actor Actor, res Resource) bool {
	is, err := a.Membership(ctx, actor, res)
	if err != nil {
		slog.Error("authz: no se pudo saber si es miembro; se niega", "recurso", res.Kind, "error", err)
		return false
	}
	return is
}

// Membership es Member sin confundir «no lo es» con no haber podido saberlo (error). Quien con un no apaga, borra o suelta
// algo usa esta: ante un error no actúa y reintenta.
func (a *Authorizer) Membership(ctx context.Context, actor Actor, res Resource) (bool, error) {
	if actor.IsAnonymous() {
		return false, nil
	}
	if d, err := a.Decide(ctx, actor, ProjectRead, res); err != nil || !d.Allowed {
		return false, err
	}
	if res.OrgID == uuid.Nil {
		p, err := a.q.GetProjectByID(ctx, res.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		res.OrgID = p.OrgID
	}
	if seenFrom(ctx, actor, res.OrgID).IsAnonymous() {
		return false, nil
	}
	if _, outside, err := a.fromNetwork(ctx, actor, res.OrgID); err != nil || outside {
		return false, err
	}
	if _, shut, err := a.fromCredential(ctx, actor, res.OrgID); err != nil || shut {
		return false, err
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return false, err
	}
	is, err := a.ownMember(ctx, actor, res)
	if err != nil || !is || s.sponsor == nil {
		return is, err
	}
	return a.ownMember(ctx, *s.sponsor, res)
}

// ownMember: basta con que una de las dos lecturas diga que sí; sin ningún sí, un fallo de cualquiera no es un no.
func (a *Authorizer) ownMember(ctx context.Context, actor Actor, res Resource) (bool, error) {
	role, orgErr := a.ownOrgRole(ctx, actor, res.OrgID)
	if orgErr == nil && role != RoleNone {
		return true, nil
	}
	roles, err := a.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: res.ProjectID, UserID: &actor.ID})
	if err == nil && len(roles) > 0 {
		return true, nil
	}
	return false, errors.Join(orgErr, err)
}
