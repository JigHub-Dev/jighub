package api

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

// Moderación en la API: las escrituras que crean contenido de quien no es del proyecto pasan por la misma puerta que las de la web
// (`community.Gate`): bloqueo del proyecto, interruptor general y límites de interacción. Un cliente de la API no se salta lo que quien
// mantiene el proyecto decidió. Respuestas: 403 con `error.code` estable.
//
//	blocked_in_project    la cuenta está bloqueada en el proyecto (puede leerlo, no participar)
//	blocked_in_org        la organización dueña del proyecto bloqueó a la cuenta
//	interaction_limited   hay un límite de interacción temporal y la cuenta cae en él; el mensaje dice hasta cuándo
//	participation_closed  el interruptor general cerró esa vía a quien no es del proyecto

// CommunityTools conecta la capa de comunidad. Se conecta con SetCommunity porque nace después que la API; sin ella no hay puerta.
type CommunityTools struct {
	Com *community.Service
	// Access dice qué lugar tiene una cuenta en un proyecto (la misma consulta de la web).
	Access community.Access
	// Pool y Jig son de los reportes de seguridad y de «Avisarme» (avisos.go). Sin Pool esas rutas contestan 503.
	Pool *pgxpool.Pool
	Jig  relwatch.Jig
	// Cloud: en la nube «Para ti» sale de los proyectos públicos; en una instalación de empresa, de lo que se puede leer.
	Cloud bool
}

// SetCommunity conecta la puerta de moderación de las escrituras y registra las rutas que solo existen con la capa de comunidad
// (votos de discusión, discusiones.go).
func (a *API) SetCommunity(t CommunityTools) {
	a.registerAvisos()
	a.com = t
	a.registerDiscussions()
	a.registerContributing()       // contribuir.go
	a.registerCommunityHealth()    // comunidad_salud.go
	a.registerOrgCommunityHealth() // comunidad_salud_org.go
	a.registerOrgAwaiting()        // esperan_org.go
	a.registerStarters()           // para_empezar.go
	a.registerSimilar()            // parecidos.go
	a.registerPublicAgents()       // agentes_publicos.go
	a.registerTopicFollows()       // temas.go
	a.registerCollections()        // colecciones.go
	a.registerCollectionWrites()
	a.registerOwnProfile()           // perfil_propio.go
	a.registerReactions()            // reacciones.go
	a.registerLinks()                // enlaces.go
	a.registerCitation()             // cita.go
	a.registerPresentation()         // presentacion.go
	a.registerContributors()         // pulso_gente.go
	a.registerHelpCredits()          // reconocidas.go
	a.registerCreditsFile()          // creditos.go
	a.registerOpenCaps()             // moderacion_topes.go
	a.registerClaims()               // apartar.go
	a.registerTakedowns()            // retiradas.go
	a.registerInteractionLimit()     // moderacion_limite.go
	a.registerOutside()              // moderacion_fuera.go
	a.registerOutreach()             // difusion.go
	a.registerPeriod()               // pulso_periodo.go
	a.registerOrgPeriod()            // pulso_org.go
	a.registerDuplicates()           // duplicados.go
	a.registerAreas()                // pulso_mantienen.go
	a.registerAwaiting()             // esperan.go
	a.registerDiscussionInactivity() // inactivas.go
	a.registerHelpOffers()           // ofrecimientos.go
	a.registerStanding()             // situacion.go
}

const blockedMessage = "Quien mantiene este proyecto limitó tu participación: puedes leerlo, no participar. La nota y cómo apelar están en la web, en la pestaña Comunidad del proyecto; si eres un agente, díselo a quien responde por ti."

// gateWrite aplica el bloqueo, el interruptor y los límites a una escritura de act (comentar, proponer…). Si algo la frena, ya
// respondió y devuelve false. Quien modera el proyecto no pasa por los límites y su petición lleva la marca para comentar en
// conversaciones bloqueadas.
func (a *API) gateWrite(w http.ResponseWriter, r *http.Request, c caller, p store.Project, act community.Action) (*http.Request, bool) {
	if a.com.Com == nil {
		return r, true
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return r, false
	}
	if a.blockedIn(w, r, c, p, u) {
		return r, false
	}
	var member, maintainer bool
	if a.com.Access != nil {
		member, maintainer = a.com.Access(ctx, u, p)
	}
	// Lo de quien mantiene (saltarse los límites, comentar en un hilo bloqueado) no pasa a un token que no puede cambiar los ajustes
	// del proyecto: queda lo que la cuenta tiene como miembro.
	if maintainer && !a.can(ctx, c, authz.ProjectSettings, p) {
		mine := authz.ActorOf(u)
		mine.Admin = false // administrar la instalación cuenta como rol en todo: es justo lo que este token no hereda
		maintainer, member = false, a.d.Authz.Member(ctx, mine, authz.ProjectRes(p))
	}
	if maintainer {
		return r.WithContext(conv.WithModerator(ctx)), true
	}
	err = a.com.Com.GateAs(ctx, p, u, act, member)
	if err == nil {
		return r, true
	}
	a.refuseGate(w, r, c, p, err, act)
	return r, false
}

// refuseGate responde a una escritura que las reglas de participación frenaron (o que no se pudieron comprobar).
func (a *API) refuseGate(w http.ResponseWriter, r *http.Request, c caller, p store.Project, err error, act community.Action) {
	if !community.IsUser(err) {
		slog.Error("api: no se pudieron comprobar las reglas de participación", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No pudimos comprobar las reglas de participación de este proyecto. Inténtalo de nuevo.")
		return
	}
	code := community.GateCode(err)
	if code == "" {
		code = "forbidden"
	}
	a.logModeration(r, c, p, code, string(act))
	fail(w, http.StatusForbidden, code, err.Error())
}

// gateBlocked es gateWrite solo con los bloqueos (del proyecto y de la organización): lo que se hace sobre lo propio (versión nueva,
// cerrar, marcar lista una propuesta) no cuenta como «proponer», pero quien está bloqueado tampoco puede, igual que en la web.
func (a *API) gateBlocked(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if a.com.Com == nil {
		return true
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return false
	}
	if a.blockedIn(w, r, c, p, u) {
		return false
	}
	if err := a.com.Com.CheckOrgBlock(r.Context(), p, u); err != nil {
		a.refuseGate(w, r, c, p, err, community.ActPropose)
		return false
	}
	return true
}

// blockedIn dice si ya contestó: 403 a quien está bloqueado en el proyecto, 500 si no se pudo consultar.
func (a *API) blockedIn(w http.ResponseWriter, r *http.Request, c caller, p store.Project, u store.User) bool {
	blocked, err := a.com.Com.BlockedInProject(r.Context(), p.ID, u)
	if err != nil {
		slog.Error("api: no se pudo consultar el bloqueo", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar si la cuenta puede participar en este proyecto. Inténtalo de nuevo.")
		return true
	}
	if !blocked {
		return false
	}
	a.logModeration(r, c, p, community.CodeBlockedInProject, "")
	fail(w, http.StatusForbidden, community.CodeBlockedInProject, blockedMessage)
	return true
}

func (a *API) logModeration(r *http.Request, c caller, p store.Project, code, act string) {
	a.au.Log(r.Context(), audit.Event{Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.Denied, IP: c.ip,
		Detail: map[string]any{"motivo": code, "acción": act, "origen": "api"}}.By(c.actor))
}
