package authz

// Contar un «no» (docs: ayuda «Qué puedo hacer aquí»). No decide nada: clasifica la razón que ya dio Decide. Las razones de
// persona, rol y alcance las explica cada superficie con sus textos; las demás (una política de la organización, la cuenta en
// pausa, el tope de los agentes...) se dicen tal cual, o el «no» saldría como si fuera cosa del rol.

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// outOfTokenScope es la razón de Decide cuando el token no lo lleva o no llega a ese recurso.
const outOfTokenScope = "el alcance del token no incluye esto"

// Las razones de decide que hablan de ser persona, de tener rol o de entrar.
var rankDenials = []string{"hay que entrar con una cuenta", "solo una persona decide esto", "solo un dueño de la organización decide esto",
	"sin acceso al proyecto", "no eres de la organización"}

const rankDenialPrefix = "hace falta el rol "

// Brake es la razón de un no que no se explica con el permiso del token, con ser persona ni con el rol. Vacío si no lo hay.
func (d Decision) Brake() string {
	if d.Allowed || d.Reason == outOfTokenScope || slices.Contains(rankDenials, d.Reason) || strings.HasPrefix(d.Reason, rankDenialPrefix) {
		return ""
	}
	return d.Reason
}

// OutOfTokenScope dice si lo negó el alcance del token.
func (d Decision) OutOfTokenScope() bool { return !d.Allowed && d.Reason == outOfTokenScope }

// OrgActions son todas las acciones de organización que decide Can, de la que menos rol pide a la que más.
func OrgActions() []Action {
	return slices.SortedFunc(maps.Keys(orgMin), func(x, y Action) int {
		return cmp.Or(cmp.Compare(orgMin[x].role.Rank(), orgMin[y].role.Rank()), cmp.Compare(x, y))
	})
}

// sessionLabel nombra las acciones que ningún token lleva, para que un «no» no enseñe solo el identificador.
func sessionLabel(a Action) string {
	switch a {
	case OrgTeamParticipate:
		return "Pedir entrar en un equipo"
	case OrgTeamsManage:
		return "Crear y administrar equipos"
	case OrgMembersManage:
		return "Gestionar miembros y sus roles"
	case OrgSettings:
		return "Cambiar los ajustes de la organización"
	case OrgAgentCreate:
		return "Crear agentes de la organización"
	case OrgBillingRead:
		return "Ver el plan, el uso y las facturas"
	case OrgBilling:
		return "Cambiar el plan y el pago"
	case OrgSecurity:
		return "Cambiar la política de seguridad de la organización"
	case OrgBoardPublish:
		return "Hacer público un tablero"
	case OrgRoles:
		return "Definir roles propios"
	case ProjectAccess:
		return "Decidir quién tiene acceso al proyecto"
	case ProjectDelete:
		return "Borrar el proyecto"
	case ProjectCredentials:
		return "Manejar las credenciales de los espejos"
	case ProjectSite:
		return "Encender y cambiar el sitio web"
	case ProjectWiki:
		return "Escribir en la wiki"
	}
	return string(a)
}

// WhoLifts dice quién quita un freno (Decision.Brake) y cómo; vacío si la razón ya lo dice.
func WhoLifts(brake string) string {
	switch brake {
	case NetworkBlocked:
		return "Entra desde una red admitida; las redes las cambia un dueño de la organización."
	case SSOTokenUnauthorized:
		return "Lo autoriza el titular del token en la web."
	case "la organización exige verificación en dos pasos o una passkey":
		return "La activa cada persona en los ajustes de seguridad de su cuenta; la de un agente, quien responde por él."
	case "la organización exige iniciar sesión con su inicio de sesión único (SSO)":
		return "Entra con el SSO de la organización."
	case SessionTooOldReason:
		return "Confirma que eres tú, o cierra la sesión y vuelve a entrar; el límite lo cambia un dueño de la organización."
	case "el agente está en pausa":
		return "La pausa la quita quien responde por el agente, en la web."
	case "quien responde por este agente ya no tiene acceso":
		return "Tiene que responder por él una persona con acceso."
	case "el agente no trabaja aquí":
		return "Quien administra el proyecto o la organización le da al agente el rol de contribuidor o más."
	case "quien responde por este agente no puede hacerlo", "quien responde por este agente no puede crear aquí":
		return "Primero tiene que poder quien responde por él: su rol lo cambia un dueño."
	case "la organización vetó a esta cuenta":
		return "El veto lo quita un dueño de la organización."
	case "la cuenta está desactivada":
		return "La reactiva la administración de la instalación."
	}
	if strings.HasPrefix(brake, "la organización limita a sus agentes") {
		return "El tope lo cambia un dueño de la organización."
	}
	return ""
}

// DeniedText es el «no» de quien solo sabe qué acción negó: qué pide y quién lo da. No mira el recurso, así que lo ajeno y lo
// que no existe contestan igual.
func DeniedText(act Action, agent bool) string {
	name := "«" + ActionLabel(act) + "» (" + string(act) + ")"
	if ActionLabel(act) == string(act) {
		name = "«" + string(act) + "»"
	}
	msg := "No tienes permiso para " + name + "."
	switch n := NeedsOf(act); {
	case agent && n.HumanOnly && !IsTokenMarked(TokenPermission(act)):
		return msg + " Lo decide una persona: pídeselo a quien responde por ti."
	case n.OrgOwner:
		return msg + " Lo decide un dueño de la organización."
	case n.Role != RoleNone && n.OfOrg:
		return msg + " Pide el rol «" + n.Role.Label() + "» o más en la organización; lo da un dueño de la organización."
	case n.Role != RoleNone:
		return msg + " Pide el rol «" + n.Role.Label() + "» o más en el proyecto; lo da quien es dueño del proyecto."
	}
	return msg
}
