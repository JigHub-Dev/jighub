package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"strconv"
	"strings"
	"time"
)

// ProviderLink es un botón «Entrar con …».
type ProviderLink struct {
	Name  string // github | google
	Label string
	Href  string
}

// PermOpt es un permiso que se puede poner en un token.
type PermOpt struct {
	Action  string
	Label   string
	Checked bool
}

// ProjectOpt es un proyecto que se puede limitar en un token.
type ProjectOpt struct {
	ID      uuid.UUID
	Label   string
	Checked bool // viene marcado (precarga por la URL)
}

// TokenRow es un token vigente (nunca lleva el secreto).
type TokenRow struct {
	ID       uuid.UUID
	Name     string
	Prefix   string
	Perms    []string
	Projects []string // vacío: todos los del titular
	Admin    bool     // lleva instance.manage
	// Environments son los únicos en los que puede desplegar; vacío: en todos.
	Environments []string
	Created      time.Time
	Expires      time.Time
	LastUsed     time.Time
	Replaced     bool // ya se rotó: sigue valiendo hasta que venza
	Expired      bool // ya venció: no vale y no se puede rotar
	Soon         bool // vence pronto y no tiene sucesor
}

// TokensVM es la pantalla de tokens de una cuenta (la propia o la de un agente).
type TokensVM struct {
	Page
	Owner      store.User
	Base       string // ruta de los formularios: /ajustes/tokens o /ajustes/agentes/<agente>/tokens
	Rows       []TokenRow
	Perms      []PermOpt
	Projects   []ProjectOpt
	TTLDays    []int
	Secret     string // el token recién creado o rotado; solo se ve en esta respuesta
	SecretName string
	ShowAgents bool // dentro de Ajustes (con pestañas)
	Form       struct{ Name string }
	Some       bool // el alcance viene en «solo los que marque aquí» (precarga por la URL)
}

// AgentRow es un agente en una lista.
type AgentRow struct {
	User        store.User
	Responsible string // «tú» o la organización
	Tokens      int
	Href        string
	Summary     *aparatos.AgentSummary // de un vistazo; nil si quien mira no lo gestiona (agentes_resumen.go)
	Day         *AgentDay              // lo de hoy (agentes_hoy.go); nil si no lo gestiona o está desactivado
	DayUnread   bool                   // no se pudo leer entero
}

// AgentsVM es la lista de agentes de una persona o de una organización.
type AgentsVM struct {
	Page
	Agents []AgentRow
	Base   string // /ajustes/agentes o /orgs/<org>/agentes
	Org    *store.Organization
	// Needs son los que piden atención; OnlyNeeds enseña solo esos (agentes_hoy.go).
	Needs     int
	OnlyNeeds bool
	// CanCreate: en la lista de una organización, quien mira puede crear agentes en ella.
	CanCreate bool
	Orgs      []store.Organization // organizaciones donde puede crear agentes (solo en Ajustes)
	Roles     []authz.Role
	Form      struct{ Handle, Name, Bio string }
	Usage     string // altas de hoy frente al tope (solo en Ajustes)
	// Projects son los que el alta ofrece; el marcado es del que se llegó. NoGrant: se llegó de uno en el que no se puede dar.
	Projects []ProjectOpt
	NoGrant  string
	// Incoming son los agentes que otra persona pide pasarle a quien mira (solo en Ajustes).
	Incoming       []store.ListAgentTransfersToRow
	IncomingUnread bool
}

// AgentRoleRow es un acceso de un agente a un proyecto.
type AgentRoleRow struct {
	Project string
	Href    string
	Role    authz.Role
	Via     string
}

// AgentVM es la pantalla de un agente.
type AgentVM struct {
	Hours  string // cómo está su horario ahora (agent_hours.go)
	Trunks string // en qué troncos puede entrar (agent_trunks.go)
	Queue  string // qué puede tomar de las colas (agent_queue_rules.go)
	Page
	Agent     store.User
	Left      []LeftItem // desactivado: los webhooks suyos que siguen enviando y quien mira puede abrir
	Base      string     // ruta base de la gestión del agente
	Resp      string     // descripción del responsable
	Access    []AgentRoleRow
	Tokens    TokensVM
	Org       *store.Organization
	CanGrant  bool
	OrgBound  bool // responde por una organización privada: solo actúa dentro de ella
	PhotoHash string
	Connect   AgentConnect
	Limits    AgentLimitsVM // sección «Topes» (topes_agente.go)
	PausedBy  string        // quién puso la pausa (agentes_pausa.go)
	// Pasar la responsabilidad (agentes_traspaso.go): solo lo ve quien responde hoy por el agente.
	Transferable  bool
	TransferTo    string // a quién se le pidió y no ha contestado
	TransferUntil time.Time
}

// OrgVM es lo común a las pantallas de una organización.
type OrgVM struct {
	Page
	Org     store.Organization
	Role    authz.Role
	Tab     string
	HasDuty bool // quien mira tiene algún cargo (org_cargos.go)
	// Se rellena según la pestaña.
	Projects   []OrgProjectRow
	Filter     *PropertyFilterVM // filtro por propiedades (propiedades.go); nil si no hay ninguna definida
	Unregister []string          // proyectos de jigd que aún no están en jighub
	Members    []MemberRow
	// SoleOwner: quien mira es el único dueño y no puede salir; Alone, además no hay otra persona; CanDelete, y la puede borrar.
	SoleOwner, Alone, CanDelete bool
	// MemberFilter acota Members; MemberTotal son los que hay sin filtrar.
	MemberFilter accounts.MemberFilter
	MemberTotal  int
	// BulkTeams son los equipos a los que se puede sumar en bloque; MarkAll pinta marcados a todos (miembros_lote.go).
	BulkTeams  []TeamLink
	MarkAll    bool
	Invites    []InviteRow
	NewInvite  string // enlace recién creado
	NewValid   string // cuántos usos y hasta cuándo vale (linkValidity)
	LinkSignup string // con el registro cerrado, para qué sirve el enlace de quien mira (linkSignupNote)
	// ByInvite: aquí sumar por nombre es invitar (la nube). Pending son las que no se han contestado.
	ByInvite   bool
	Pending    []NamedInvite
	AcceptHint string         // dónde se aceptan las pendientes (web.acceptHint)
	Providers  []ProviderLink // con qué se puede crear la cuenta desde un enlace de invitación
	Teams      []TeamRow
	Team       *TeamVM
	CanVeto    bool // puede vetar a quien puso el directorio
	CanManage  bool // dueño: miembros y auditoría
	CanTeams   bool // mantenedor: equipos y proyectos
	CanBilling bool // mantenedor en el modo cloud: la pestaña «Plan y facturación»

	InviteUsage string // invitaciones de hoy y sin contestar, frente a sus topes
	// CanNewProject: puede crear proyectos aquí (pestaña Proyectos).
	CanNewProject bool
	// CanCopySettings: administra alguno y hay más de uno: se le ofrece copiar ajustes (copiar_ajustes.go).
	CanCopySettings bool
	Roles           []authz.Role
	Agents          AgentsVM

	// No se pudieron leer las invitaciones o los enlaces: se dice, que no parezca que no hay.
	PendingUnread, InvitesUnread bool
}

// OrgProjectRow es un proyecto de una organización.
type OrgProjectRow struct {
	Jig        string // nombre en jigd
	Name       string
	Href       string
	Visibility string
	Role       authz.Role
	Props      []string // «nombre: valor» de cada propiedad puesta
	Missing    []string // nombres de las propiedades obligatorias sin valor
}

// MemberRow es un miembro de una organización.
type MemberRow struct {
	UserID uuid.UUID
	Handle string
	Name   string
	Kind   string
	Role   authz.Role
	Joined time.Time
	Self   bool
	// OwnerPending: se le propuso ser dueña y todavía no lo aceptó.
	OwnerPending bool
	// FromDirectory: la puso el directorio; desde aquí no se quita.
	FromDirectory bool
	Left          []LeftItem // lo que deja puesto si se la quita (dejado.go)
}

// InviteRow es una invitación pendiente.
type InviteRow struct {
	ID      uuid.UUID
	Role    authz.Role
	Note    string
	Expires time.Time
	By      string // quién lo creó
	Claimed string // quién creó su cuenta con él y todavía no aceptó
	Expired bool   // caducó sin usarse (se enseña un tiempo)
	Uses    int
	Used    int
	Joined  []string
	// AccessUntil es el día en que caducará el acceso que da, ya escrito; vacío si no caduca.
	AccessUntil string
}

// TeamRow es un equipo en la lista, con sus subequipos.
type TeamRow struct {
	ID       uuid.UUID
	Slug     string
	Name     string
	Desc     string
	Members  int
	Children []TeamRow
}

// TeamLink nombra un equipo que la ficha enlaza u ofrece.
type TeamLink struct {
	ID   uuid.UUID
	Slug string
	Name string
}

// TeamAccessRow es un proyecto al que llega un equipo; From es el antepasado del que lo hereda (nil: dado a él).
type TeamAccessRow struct {
	Slug string
	Name string
	Role authz.Role
	From *TeamLink
}

// TeamVM es un equipo con sus miembros y su sitio en el árbol.
type TeamVM struct {
	Team        store.Team
	Members     []store.ListTeamMembersRow
	Parent      *TeamLink
	Children    []TeamLink
	Options     []TeamLink // de los que puede colgar
	Access      []TeamAccessRow
	ViaSubteams []store.ListSubteamMembersRow
	// Pedir entrar (equipos_peticiones.go).
	CanMembers bool // administra equipos o mantiene este: suma, quita y contesta
	// Manageable son los proyectos cuyo acceso decide quien mira, para dárselo al equipo en bloque.
	Manageable []accounts.TeamProject
	CanAsk     bool // miembro de la organización que puede pedir entrar
	Asked      bool // ya lo pidió y está sin contestar
	CanLeave   bool // está dentro y puede irse por su cuenta
	SelfFed    bool // lo llena el proveedor de identidad
	CanVeto    bool // puede vetar en la organización a quien puso el directorio
	Requests   []store.ListPendingTeamJoinRequestsRow
	// Fed son el equipo y los subequipos suyos que llena el proveedor de identidad; Choices, lo que heredarían con cada
	// padre posible. CanAllow: cuelga de otro, hay proveedor y aún no puede llenarlo.
	Fed      []string
	Choices  []TeamChoice
	CanAllow bool
	// ReviewRule es cómo se reparte lo que se le pide revisar (accounts.SetTeamReviewRule).
	ReviewRule store.TeamReviewRule
}

// TeamChoice es un padre posible y lo que da.
type TeamChoice struct {
	Name   string
	Access []TeamAccessRow
}

// AuditRow es una línea de la auditoría.
type AuditRow struct {
	At       time.Time
	Actor    string
	Kind     string
	Action   string
	Resource string
	Href     string // a lo que dejó el hecho, si aún se puede abrir
	Result   string
	IP       string
	Detail   string
	OrgSlug  string // solo en la auditoría de toda la instalación
	// En el registro de seguridad: la credencial propia (o de un agente a cargo) con la que o sobre la que fue.
	Credential     string
	CredentialName string
}

// ProjectSettingsVM es Ajustes de un proyecto (General y Acceso).
type ProjectSettingsVM struct {
	Page
	Ref         ProjectRef
	Tab         string
	MyRole      authz.Role
	CanAccess   bool // dueño del proyecto: acceso, visibilidad
	CanPush     bool // hay pestaña «Envío a git»: la instalación lo admite o ya hay un destino que apagar
	Visibility  []VisOpt
	Roles       []ProjectRoleRow
	Teams       []store.Team
	AllRoles    []authz.Role
	OrgRole     authz.Role
	Badge       BadgeVM // «Insignia para tu README» (insignia.go)
	Closing     string  // en qué difiere jig de lo que dice la visibilidad (jigNote)
	JigLink     string  // página del enlace con jig, si el registro está desligado
	ByInvite    bool    // la nube: quien no es de la organización acepta antes de tener acceso
	Pending     []NamedInvite
	AcceptHint  string // dónde se aceptan las pendientes (web.acceptHint)
	Links       []InviteRow
	NewLink     string          // enlace recién creado
	NewValid    string          // cuántos usos y hasta cuándo vale (linkValidity)
	LinkSignup  string          // con el registro cerrado, para qué sirve el enlace de quien mira (linkSignupNote)
	CustomRoles []CustomRoleRow // los roles propios que se pueden poner aquí (roles_propios.go)

	// No se pudieron leer las invitaciones o los enlaces: se dice, que no parezca que no hay.
	PendingUnread, LinksUnread bool
}

// VisOpt es una opción de visibilidad.
type VisOpt struct {
	Value   string
	Label   string
	Hint    string
	Checked bool
	// Disabled y Link: lo que hoy no se puede elegir y dónde se cambia eso.
	Disabled       bool
	Link, LinkText string
}

// ProjectRoleRow es un acceso directo a un proyecto.
type ProjectRoleRow struct {
	ID      uuid.UUID
	Kind    string // user | agent | team
	Handle  string
	Name    string
	Role    authz.Role
	Inherit string // de un equipo: los subequipos que también lo tienen, ya unidos
	// Expires es cuándo caduca, ya escrito; ExpiresValue, el día del campo de fecha. Vacíos: no caduca.
	Expires, ExpiresValue string
	Next                  authz.Role // a qué rol vuelve al vencer; vacío si a ninguno
	Custom                string     // nombre del rol propio que tiene encima de Role (roles_propios.go)
	Left                  []LeftItem // lo que deja puesto en este proyecto si se le quita (dejado.go)
}

func ItoaN(n int) string { return strconv.Itoa(n) }

func Fecha(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return ui.Fecha(t.Local())
}

func FechaHora(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return ui.FechaHora(t.Local())
}

func JoinList(items []string) string { return strings.Join(items, ", ") }

func pillaRol(r authz.Role) string {
	switch r {
	case authz.RoleOwner:
		return "accion"
	case authz.RoleMaintainer:
		return "info"
	}
	return "neutro"
}

func VisPill(v string) string {
	switch v {
	case authz.VisPublic:
		return "info"
	case authz.VisInternal:
		return "aviso"
	}
	return "neutro"
}
