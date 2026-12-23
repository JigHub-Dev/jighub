package vadmin

import (
	"jighub/internal/accounts"
	"jighub/internal/salud"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
	"strings"
	"time"
)

// AdminHomeVM es el panel de la instalación.
type AdminHomeVM struct {
	vbase.Page
	Ov             accounts.InstanceOverview
	Mode, Version  string
	Signup         string // JIGHUB_SIGNUP, explicado (adminSignup)
	DBOK, JigdOK   bool
	DBMs, JigdMs   int64
	KeyAge, KeyMax string
	KeyOld, HasKey bool
	OAuthReg       vbase.OAuthRegVM
	Copies         AdminCopiesVM
	Update         AdminUpdateVM
	Install        *vcomunidad.InstallNotice // lo que falta por configurar; nil: nada, o se ocultó
	Unapplied      string                    // recuento de lo anotado como eliminado y sin aplicar a esta base (purgados.go)
	Health         []salud.Senal             // comprobaciones de la instalación (internal/salud)
	Channels       []string                  // por dónde llegan los avisos; vacío: nadie los recibe
	Reads          AdminReadsVM
}

// AdminReadsVM es el interruptor «clonar sin cuenta».
type AdminReadsVM struct {
	On      bool   // la fila dice «true»
	Blocked string // por qué no se puede encender; vacío: se puede
}

// AdminCopiesVM son las copias de proyectos borrados que jig guarda y que no paga nadie (espacio/copias.go).
type AdminCopiesVM struct {
	Rows  []AdminCopy
	More  int    // las que no caben en la lista
	Total string // lo que ocupan todas
	Error bool   // jig no contestó
}

// AdminCopy es una de esas copias.
type AdminCopy struct{ Project, Size, Until string }

// AdminUpdateVM es el aviso de versión nueva; On es false sin JIGHUB_UPDATE_CHECK_URL.
type AdminUpdateVM struct {
	On, Error, Newer bool
	Version, Notes   string
	Age              string // desde la última consulta que salió bien
}

func adminChannels(channels []string) string {
	if len(channels) == 0 {
		return "Nadie recibe estos avisos: configura el correo saliente o JIGHUB_ALERT_WEBHOOK_URL."
	}
	return "Cuando algo sigue mal, el aviso llega por: " + strings.Join(channels, ", ") + "."
}

// AdminAccountRow es una cuenta en la lista de administración.
type AdminAccountRow struct {
	Handle, Name, Kind     string
	Disabled, Admin, Self  bool
	Orgs, Sessions, Tokens int
	Created                time.Time
}

// AdminAccountsVM es la lista de cuentas.
type AdminAccountsVM struct {
	vbase.Page
	Rows           []AdminAccountRow
	Q, Kind, State string
	Recent         bool   // solo las altas de las últimas 24 h
	Return         string // dirección a la que vuelven los formularios (esta misma lista con sus filtros)
	Prev, Next     string
	Active         bool
	MailOn         bool // hay correo saliente
}

// AdminOrgsVM es la lista de organizaciones.
type AdminOrgsVM struct {
	vbase.Page
	Rows []store.AdminListOrgsRow
	Q    string
	// Ownerless deja solo las que no tienen ningún dueño activo.
	Ownerless bool
}

// AdminOrgVM es una organización con todos sus miembros.
type AdminOrgVM struct {
	vbase.Page
	Org     store.Organization
	Members []store.ListOrgMembersRow
	// Planes (solo en la nube): el actual y los que se pueden asignar.
	Plans       []vbase.AuditOption
	Plan, InUse string
	// Networks son las redes desde las que se usa lo suyo (redes.go); ninguna, sin límite.
	Networks []string
	// Space es lo que ocupa contra su tope (admin_orgs.go).
	Space AdminOrgSpace
}
