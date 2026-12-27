package authz

// Contar un «no» (docs: ayuda «Qué puedo hacer aquí»). No decide nada: clasifica la razón que ya dio Decide. Las razones de
// persona, rol y alcance las explica cada superficie con sus textos; las demás (una política de la organización, la cuenta en
// pausa, el tope de los agentes...) se dicen tal cual, o el «no» saldría como si fuera cosa del rol.

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// outOfTokenScope es la razón de Decide cuando el token no lo lleva o no llega a ese recurso.
const outOfTokenScope = "el alcance del token no incluye esto" // idioma: no, motivo que comparan los programas

// Las razones de decide que hablan de ser persona, de tener rol o de entrar.
var rankDenials = []string{"hay que entrar con una cuenta", "solo una persona decide esto", "solo un dueño de la organización decide esto", // idioma: no, motivo que comparan los programas
	"sin acceso al proyecto", "no eres de la organización"} // idioma: no, motivo que comparan los programas

const rankDenialPrefix = "hace falta el rol " // idioma: no, motivo que comparan los programas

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

// sessionText nombra las acciones que ningún token lleva, para que un «no» no enseñe solo el identificador.
func sessionText(a Action) (idioma.Texto, bool) {
	switch a {
	case OrgTeamParticipate:
		return textos.OrgFActTeamJoin, true
	case OrgTeamsManage:
		return textos.OrgFActTeams, true
	case OrgMembersManage:
		return textos.OrgFActMembers, true
	case OrgSettings:
		return textos.OrgFActOrgSettings, true
	case OrgAgentCreate:
		return textos.OrgFActOrgAgents, true
	case OrgBillingRead:
		return textos.OrgFActBillingRead, true
	case OrgBilling:
		return textos.OrgFActBilling, true
	case OrgSecurity:
		return textos.OrgFActSecurity, true
	case OrgRoles:
		return textos.OrgFActRoles, true
	case ProjectAccess:
		return textos.OrgFActAccess, true
	case ProjectDelete:
		return textos.OrgFActDelete, true
	case ProjectCredentials:
		return textos.OrgFActCredentials, true
	case ProjectSite:
		return textos.OrgFActSite, true
	case ProjectWiki:
		return textos.OrgFActWiki, true
	}
	return idioma.Texto{}, false
}

func sessionLabel(a Action) string {
	if t, ok := sessionText(a); ok {
		return t.En(idioma.ES)
	}
	return string(a)
}

func sessionLabelIn(ctx context.Context, a Action) string {
	if t, ok := sessionText(a); ok {
		return t.T(ctx)
	}
	return string(a)
}

// WhoLifts dice quién quita un freno (Decision.Brake) y cómo; vacío si la razón ya lo dice.
func WhoLifts(brake string) string {
	switch brake {
	case NetworkBlocked:
		return "Entra desde una red admitida; las redes las cambia un dueño de la organización." // idioma: no, solo lo recibe la API
	case SSOTokenUnauthorized:
		return "Lo autoriza el titular del token en la web." // idioma: no, solo lo recibe la API
	case "la organización exige verificación en dos pasos o una passkey": // idioma: no, solo lo recibe la API
		return "La activa cada persona en los ajustes de seguridad de su cuenta; la de un agente, quien responde por él." // idioma: no, solo lo recibe la API
	case "la organización exige iniciar sesión con su inicio de sesión único (SSO)": // idioma: no, solo lo recibe la API
		return "Entra con el SSO de la organización." // idioma: no, solo lo recibe la API
	case SessionTooOldReason:
		return "Confirma que eres tú, o cierra la sesión y vuelve a entrar; el límite lo cambia un dueño de la organización." // idioma: no, solo lo recibe la API
	case "el agente está en pausa": // idioma: no, solo lo recibe la API
		return "La pausa la quita quien responde por el agente, en la web." // idioma: no, solo lo recibe la API
	case "quien responde por este agente ya no tiene acceso": // idioma: no, solo lo recibe la API
		return "Tiene que responder por él una persona con acceso." // idioma: no, solo lo recibe la API
	case "el agente no trabaja aquí": // idioma: no, solo lo recibe la API
		return "Quien administra el proyecto o la organización le da al agente el rol de contribuidor o más." // idioma: no, solo lo recibe la API
	case "quien responde por este agente no puede hacerlo", "quien responde por este agente no puede crear aquí": // idioma: no, solo lo recibe la API
		return "Primero tiene que poder quien responde por él: su rol lo cambia un dueño." // idioma: no, solo lo recibe la API
	case "la organización vetó a esta cuenta": // idioma: no, solo lo recibe la API
		return "El veto lo quita un dueño de la organización." // idioma: no, solo lo recibe la API
	case "la cuenta está desactivada": // idioma: no, solo lo recibe la API
		return "La reactiva la administración de la instalación." // idioma: no, solo lo recibe la API
	}
	if strings.HasPrefix(brake, "la organización limita a sus agentes") { // idioma: no, solo lo recibe la API
		return "El tope lo cambia un dueño de la organización." // idioma: no, solo lo recibe la API
	}
	return "" // idioma: no, solo lo recibe la API
}

// namedIn es la acción como se nombra en un «no»: su etiqueta entre comillas y su nombre.
func namedIn(ctx context.Context, act Action) string {
	label := ActionLabelIn(ctx, act)
	quoted := func(s string) string {
		if idioma.Actual(ctx) == idioma.ES {
			return "«" + s + "»"
		}
		return "“" + s + "”"
	}
	if label == string(act) {
		return quoted(string(act))
	}
	return quoted(label) + " (" + string(act) + ")"
}

// DeniedText es el «no» de quien solo sabe qué acción negó: qué pide y quién lo da. No mira el recurso, así que lo ajeno y lo
// que no existe contestan igual.
func DeniedText(act Action, agent bool) string {
	return DeniedTextIn(idioma.Con(context.Background(), string(idioma.ES)), act, agent)
}

// MissingFromTokenTextIn es el «no» de cuando lo que falta lo pone el token y no la cuenta.
func MissingFromTokenTextIn(ctx context.Context, act Action) string {
	return textos.OrgFDenied.T(ctx, namedIn(ctx, act)) + textos.OrgFDeniedToken.T(ctx)
}

// DeniedTextIn es DeniedText en el idioma de ctx.
func DeniedTextIn(ctx context.Context, act Action, agent bool) string {
	msg := textos.OrgFDenied.T(ctx, namedIn(ctx, act))
	switch n := NeedsOf(act); {
	case agent && n.HumanOnly && !IsTokenMarked(TokenPermission(act)):
		return msg + textos.OrgFDeniedPerson.T(ctx)
	case n.OrgOwner:
		return msg + textos.OrgFDeniedOwner.T(ctx)
	case n.Role != RoleNone && n.OfOrg:
		return msg + textos.OrgFDeniedOrgRole.T(ctx, n.Role.LabelIn(ctx))
	case n.Role != RoleNone:
		return msg + textos.OrgFDeniedProjectRole.T(ctx, n.Role.LabelIn(ctx))
	}
	return msg
}
