package vadmin

import (
	"context"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/salud"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// readsCommand es la orden que aplica en el servidor la lectura sin cuenta.
const readsCommand = "lecturas aplicar" // idioma: no, nombre de una orden

// AdminSize escribe un tamaño como quota.Size, con punto decimal en inglés.
func AdminSize(ctx context.Context, n int64) string {
	s := quota.Size(n)
	if idioma.Actual(ctx) != idioma.ES {
		s = strings.Replace(s, ",", ".", 1)
	}
	return s
}

// AdminNum es un entero sin punto de millar en español y con coma en inglés.
func AdminNum(ctx context.Context, n int) string {
	if idioma.Actual(ctx) == idioma.ES {
		return strconv.Itoa(n)
	}
	return idioma.Numero(ctx, n)
}

// orgAFecha es como vbase.Fecha, en el idioma de ctx.
func orgAFecha(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.Dia(ctx, t.Local())
}

// orgAFechaHora es como vbase.FechaHora, en el idioma de ctx.
func orgAFechaHora(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.DiaHora(ctx, t.Local())
}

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

func adminChannels(ctx context.Context, channels []string) string {
	if len(channels) == 0 {
		return textos.OrgAChannelsNone.T(ctx)
	}
	return textos.OrgAChannels.T(ctx, strings.Join(channels, ", "))
}

// adminHealthLink es la página donde se arregla lo que está mal; vacía: se arregla fuera de la web.
func adminHealthLink(ctx context.Context, c salud.Senal) (href, label string) {
	if c.Estado != salud.Mal {
		return "", ""
	}
	switch c.Clave {
	case salud.Cola, salud.Trabajos:
		return "/admin/trabajos", textos.OrgAJobs.T(ctx)
	case salud.RespaldoAtrasado, salud.RespaldoFallido, salud.RespaldoSitio:
		return "/admin/respaldos", textos.OrgATabBackups.T(ctx)
	case salud.Disco:
		return "/admin/diagnostico", textos.OrgASupportReport.T(ctx)
	case salud.Correo:
		return "#ad-soporte-t", textos.OrgATestMail.T(ctx) // el botón está más abajo en la misma página
	}
	return "", ""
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
	// Limited son las cuentas a las que la API o MCP contestó 429 en los últimos LimitedDays días (sin filtros, primera página).
	Limited     []AdminLimitedRow
	LimitedDays int
}

// AdminLimitedRow es una cuenta que topó: cuántas veces y el último día.
type AdminLimitedRow struct {
	Handle  string
	Refused int64
	Last    string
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
