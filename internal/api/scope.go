package api

import (
	"net/http"
	"strings"
)

// PinnedOrg dice a qué organización pertenece lo que pide una ruta de la API, si la dirección lo dice: el {org} de
// /api/v1/orgs/{org}/… y de /api/v1/projects/{org}/{project}/…. Es lo que el modo cloud usa para correr la petición bajo la
// RLS de esa organización (web/rls.go). Las demás rutas de la API (la persona autenticada, listas de lo visible, la
// especificación) no tienen una sola organización: son de mantenimiento y lo declara la lista crossOrg.
//
// ok es falso si la dirección no nombra organización; slug puede venir vacío si la dirección está incompleta
// (/api/v1/orgs/), y entonces la petición no ve nada.
func PinnedOrg(path string) (slug string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "v1" {
		return "", false
	}
	switch parts[2] {
	case "orgs", "projects":
		if len(parts) >= 4 {
			return parts[3], true
		}
	}
	return "", false
}

// crossOrg son las rutas de la API que cruzan organizaciones por naturaleza: devuelven lo que el token puede ver en todas.
// Corren con contexto de mantenimiento; el filtro lo hacen las propias consultas y authz. Una ruta nueva que no lleve {org}
// en la dirección debe añadirse aquí (la prueba TestRutasDeLaAPIEstanClasificadas falla si no).
var crossOrg = map[string]string{
	"GET /api/v1/user":                                              "la persona autenticada y sus organizaciones",
	"GET /api/v1/rate_limit":                                        "el cupo de quien llama, también el de cada una de sus organizaciones",
	"GET /api/v1/agents/{handle}/activity":                          "lo que hizo un agente en los proyectos: cruza organizaciones (internal/bitacora)",
	"GET /api/v1/agents/{handle}/activity/summary":                  "el resumen de lo que hizo un agente: cruza organizaciones",
	"GET /api/v1/agents/{handle}/report":                            "informe de un agente: cruza organizaciones; decide proyecto por proyecto (internal/parte)",
	"GET /api/v1/agents/{handle}/report/markdown":                   "el mismo informe como archivo",
	"GET /api/v1/agents/{handle}/revertible":                        "lo de un agente que sigue en pie: cruza organizaciones; decide proyecto por proyecto (internal/parte)",
	"GET /api/v1/agents/{handle}/hours":                             "el horario es de la cuenta del agente, no de una organización",
	"GET /api/v1/agents/{handle}/trunks":                            "los troncos permitidos son de la cuenta del agente, no de una organización",
	"GET /api/v1/user/events":                                       "avisos de la persona desde un cursor, de todos sus proyectos",
	"POST /api/v1/agents/{handle}/halt":                             "la parada es de la cuenta del agente; quién la pone lo decide quien responde por él",
	"POST /api/v1/agents/{handle}/pause":                            "la pausa es de la cuenta del agente; quién la pone lo decide quien responde por él",
	"POST /api/v1/agents/{handle}/revoke-credentials":               "las credenciales son de la cuenta del agente; quién las corta lo decide quien responde por él",
	"POST /api/v1/user/agents/pause":                                "pausa los agentes a cargo; cada uno se decide por quién responde por él",
	"POST /api/v1/user/agents/halt":                                 "para los agentes a cargo de la persona; no son de una organización",
	"GET /api/v1/user/agents":                                       "los agentes a cargo de la persona, de ella y de sus organizaciones",
	"GET /api/v1/user/notifications":                                "avisos de la persona, de todos sus proyectos",
	"GET /api/v1/user/subscriptions":                                "lo que la persona sigue o silencia, de todos sus proyectos",
	"GET /api/v1/user/subscriptions/projects":                       "proyectos que la persona observa, de varias organizaciones",
	"GET /api/v1/user/release-watches":                              "versiones que la persona vigila, de varias organizaciones",
	"GET /api/v1/user/watches":                                      "lo que la persona sigue en el código, de varias organizaciones",
	"GET /api/v1/user/saved-for-later":                              "lo que la cuenta guardó para después, de varias organizaciones",
	"DELETE /api/v1/user/watches/{id}":                              "quita algo que sigue la persona, sea de la organización que sea",
	"GET /api/v1/user/consumption":                                  "topes de la cuenta de quien llama: cuentan en todas sus organizaciones",
	"GET /api/v1/user/limits":                                       "topes del agente, que son de su cuenta y no de una organización",
	"GET /api/v1/user/upload":                                       "topes de la instalación y espacio personal de quien llama",
	"GET /api/v1/user/summary-requests":                             "resúmenes que espera la persona, de todos sus proyectos",
	"GET /api/v1/user/today":                                        "resumen del día de la persona, de todos sus proyectos",
	"GET /api/v1/user/red-projects":                                 "cuáles de los proyectos que se ven están en rojo, de varias organizaciones",
	"GET /api/v1/user/activity":                                     "actividad de lo que la cuenta sigue u observa, de varias organizaciones",
	"GET /api/v1/user/swarm-report":                                 "parte del enjambre: lo de todos los proyectos de los que quien llama es miembro",
	"POST /api/v1/user/swarm-report/seen":                           "marca propia de hasta dónde miró el parte, sin organización",
	"GET /api/v1/user/swarm-report/markdown":                        "el mismo parte como archivo",
	"GET /api/v1/user/review-queue":                                 "lo que le toca revisar a la persona, de todos sus proyectos",
	"GET /api/v1/user/errands":                                      "los recados que esperan a un agente, de todos sus proyectos",
	"POST /api/v1/user/errands/{id}/ack":                            "acuse de un recado: el agente no dice de qué proyecto es",
	"GET /api/v1/user/resume":                                       "lo que un agente tenía a medias, de todos sus proyectos",
	"GET /api/v1/user/queue":                                        "la cola de agentes de todos los proyectos de quien llama",
	"POST /api/v1/user/queue/next":                                  "toma el siguiente de la cola de cualquiera de sus proyectos",
	"GET /api/v1/user/today/email":                                  "la suscripción propia: los proyectos elegidos son de varias organizaciones",
	"PUT /api/v1/user/today/email":                                  "la suscripción propia: los proyectos que elige son de varias organizaciones",
	"GET /api/v1/user/topics":                                       "temas que sigue la persona",
	"PUT /api/v1/user/topics/{topic}":                               "preferencia propia, sin organización",
	"DELETE /api/v1/user/topics/{topic}":                            "preferencia propia, sin organización",
	"PUT /api/v1/user/notifications/{id}":                           "un aviso propio, del proyecto que sea",
	"POST /api/v1/user/notifications/bulk":                          "avisos propios, de todos sus proyectos",
	"POST /api/v1/user/notifications/done-all":                      "todos los avisos propios, de todos sus proyectos",
	"GET /api/v1/user/access-report":                                "lo que puede la persona o un agente suyo, en todas sus organizaciones",
	"GET /api/v1/user/saved-replies":                                "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"POST /api/v1/user/saved-replies":                               "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"PATCH /api/v1/user/saved-replies/{id}":                         "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"DELETE /api/v1/user/saved-replies/{id}":                        "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"GET /api/v1/user/sessions":                                     "sesiones y credenciales de la cuenta y de sus agentes: no son de una organización",
	"DELETE /api/v1/user/sessions/{kind}/{id}":                      "sesiones y credenciales de la cuenta y de sus agentes: no son de una organización",
	"POST /api/v1/user/sessions/close-all":                          "sesiones y credenciales de la cuenta y de sus agentes: no son de una organización",
	"DELETE /api/v1/user/issue-views/{id}":                          "búsquedas guardadas de issues: son de la cuenta, no de una organización",
	"GET /api/v1/user/issue-views":                                  "búsquedas guardadas de issues: son de la cuenta, no de una organización",
	"PATCH /api/v1/user/issue-views/{id}":                           "búsquedas guardadas de issues: son de la cuenta, no de una organización",
	"POST /api/v1/user/issue-views":                                 "búsquedas guardadas de issues: son de la cuenta, no de una organización",
	"GET /api/v1/user/saved-searches":                               "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"POST /api/v1/user/saved-searches":                              "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"DELETE /api/v1/user/saved-searches/{id}":                       "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"GET /api/v1/user/saved-searches/{id}/evolution":                "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"PUT /api/v1/user/saved-searches/{id}/goal":                     "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"POST /api/v1/user/saved-searches/{id}/sample":                  "búsquedas guardadas de la persona: son de la cuenta, no de una organización",
	"GET /api/v1/fragments":                                         "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments":                                        "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}":                                   "fragmentos: son de una persona, no de una organización",
	"PATCH /api/v1/fragments/{key}":                                 "fragmentos: son de una persona, no de una organización",
	"DELETE /api/v1/fragments/{key}":                                "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments/{key}/copy":                             "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments/{key}/restore":                          "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/versions":                          "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/versions/{rev}":                    "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/comments":                          "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments/{key}/comments":                         "fragmentos: son de una persona, no de una organización",
	"DELETE /api/v1/fragments/{key}/comments/{id}":                  "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/users/{user}/fragments":                            "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/orgs":                                              "organizaciones de la persona",
	"GET /api/v1/projects":                                          "proyectos visibles para el token, de varias organizaciones",
	"GET /api/v1/issues":                                            "issues asignados o creados por la persona, de varias organizaciones",
	"GET /api/v1/proposals":                                         "propuestas de la persona y por revisar, de varias organizaciones",
	"GET /api/v1/proposal-sources":                                  "derivados desde los que proponer: el derivado y su original pueden ser de organizaciones distintas",
	"GET /api/v1/search/uses":                                       "quién usa un símbolo desde los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/definition":                                 "la definición de un nombre en los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/symbols":                                    "definiciones por nombre en los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/impact":                                     "quién usa lo que un cambio toca, en proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/code":                                       "código de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/files":                                      "archivos de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/change-comments":                            "conversación de los cambios de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/changes":                                    "cambios de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/issues":                                     "issues y propuestas de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/discussions":                                "discusiones de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/questions":                                  "preguntas de agentes de los proyectos de los que el token es miembro, de varias organizaciones",
	"GET /api/v1/search/wiki":                                       "wikis de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/webhook-event-types":                               "catálogo fijo, sin datos de organización",
	"GET /api/v1/user/stars":                                        "destacados de la persona, de varias organizaciones",
	"GET /api/v1/users/{user}":                                      "perfil de una cuenta: sus proyectos están en varias organizaciones",
	"GET /api/v1/users/{user}/contributions":                        "la actividad de una cuenta: sus proyectos están en varias organizaciones",
	"GET /api/v1/users/{user}/followers":                            "quién sigue a una cuenta: no es de una organización",
	"GET /api/v1/users/{user}/following":                            "a quién sigue una cuenta: cuentas y organizaciones de cualquiera",
	"GET /api/v1/users/{user}/lists":                                "listas de una cuenta: sus proyectos están en varias organizaciones",
	"GET /api/v1/users/{user}/starred":                              "destacados de una cuenta: de varias organizaciones",
	"GET /api/v1/users/{user}/work":                                 "lo que hizo una cuenta: sus proyectos están en varias organizaciones",
	"PUT /api/v1/users/{user}/follow":                               "seguir a una cuenta: no es de una organización",
	"DELETE /api/v1/users/{user}/follow":                            "dejar de seguir a una cuenta: no es de una organización",
	"GET /api/v1/explore":                                           "directorio público de proyectos",
	"GET /api/v1/explore/agents":                                    "directorio público de agentes",
	"GET /api/v1/explore/for-you":                                   "sugerencias a partir de lo que la cuenta sigue, de varias organizaciones",
	"GET /api/v1/topics":                                            "temas del directorio público",
	"GET /api/v1/collections":                                       "colecciones de proyectos públicos",
	"GET /api/v1/collections/{slug}":                                "una colección de proyectos públicos",
	"POST /api/v1/collections":                                      "curar colecciones: sus proyectos pueden ser de varias organizaciones",
	"PATCH /api/v1/collections/{slug}":                              "curar colecciones: sus proyectos pueden ser de varias organizaciones",
	"DELETE /api/v1/collections/{slug}":                             "curar colecciones: sus proyectos pueden ser de varias organizaciones",
	"GET /api/v1/user/first-steps":                                  "primeros pasos de la cuenta: cuentan lo de todas sus organizaciones",
	"GET /api/v1/user/design":                                       "el diseño del perfil propio",
	"POST /api/v1/user/design":                                      "el diseño del perfil propio",
	"GET /api/v1/user/profile":                                      "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"PATCH /api/v1/user/profile":                                    "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"GET /api/v1/user/lists":                                        "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"POST /api/v1/user/lists":                                       "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"GET /api/v1/user/lists/{slug}":                                 "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"PATCH /api/v1/user/lists/{slug}":                               "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"DELETE /api/v1/user/lists/{slug}":                              "la cuenta propia: sus proyectos pueden ser de varias organizaciones",
	"GET /api/v1/starters":                                          "issues para empezar de proyectos públicos",
	"GET /api/v1/starters/projects":                                 "proyectos que piden ayuda, de varias organizaciones",
	"GET /api/v1/user/claims":                                       "tareas apartadas de la persona, de varias organizaciones",
	"GET /api/v1/user/contributions":                                "lo que la persona mandó a proyectos ajenos, de varias organizaciones",
	"GET /api/v1/user/takedowns":                                    "lo oculto o retirado de la cuenta, de varias organizaciones",
	"GET /api/v1/user/reports":                                      "los reportes que puso la cuenta, de varias organizaciones",
	"GET /api/v1/help":                                              "la ayuda de la instalación, sin datos de organización",
	"GET /api/v1/help/{page}":                                       "la ayuda de la instalación, sin datos de organización",
	"GET /api/v1/openapi.json":                                      "especificación, sin datos de organización",
	"GET /api/v1/apps":                                              "directorio de aplicaciones: las aplicaciones no son de una organización",
	"GET /api/v1/apps/{client}":                                     "ficha de una aplicación del directorio",
	"GET /api/v1/user/apps":                                         "aplicaciones instaladas en la cuenta de la persona",
	"GET /api/v1/user/usage":                                        "uso de los tokens y aplicaciones de la cuenta, en todas sus organizaciones",
	"GET /api/v1/instance/audit-log":                                "la auditoría de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/audit-log/export":                         "exporta la auditoría de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/status-page":                              "la página de estado y los incidentes de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/status-page":                              "publica o retira la página de estado de la instalación; solo quien la administra",
	"POST /api/v1/instance/status-page/incidents":                   "abre un incidente de toda la instalación; solo quien la administra",
	"POST /api/v1/instance/status-page/incidents/{id}":              "actualiza un incidente de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/backups":                                  "los respaldos de toda la instalación; solo quien la administra",
	"POST /api/v1/instance/backups":                                 "pide un respaldo de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/sites":                                    "los sitios de todos los proyectos; solo quien administra la instalación",
	"POST /api/v1/instance/sites/{org}/{project}/block":             "apaga el sitio de cualquier proyecto; solo quien administra la instalación",
	"DELETE /api/v1/instance/sites/{org}/{project}/block":           "permite el sitio de cualquier proyecto; solo quien administra la instalación",
	"GET /api/v1/instance/setup":                                    "lo que falta por configurar en la instalación; solo quien la administra",
	"GET /api/v1/instance/accounts/{handle}/limits":                 "los topes propios de cualquier cuenta; solo quien administra la instalación",
	"DELETE /api/v1/instance/accounts/{handle}/limits/{limit}":      "devuelve una cuenta al tope de la instalación; solo quien la administra",
	"GET /api/v1/instance/import-leftovers":                         "las importaciones sin terminar de toda la instalación; solo quien la administra",
	"DELETE /api/v1/instance/import-leftovers/{id}":                 "quita un apunte de importación de cualquiera; solo quien administra la instalación",
	"POST /api/v1/instance/accounts/{handle}/suspend":               "suspende cualquier cuenta; solo quien administra la instalación",
	"POST /api/v1/instance/accounts/{handle}/unsuspend":             "levanta la suspensión de cualquier cuenta; solo quien administra la instalación",
	"GET /api/v1/instance/app-reviews":                              "las aplicaciones de toda la instalación por revisar; solo quien la administra",
	"POST /api/v1/instance/app-reviews/{id}/approve":                "publica una ficha del directorio; solo quien administra la instalación",
	"POST /api/v1/instance/app-reviews/{id}/reject":                 "devuelve una ficha del directorio; solo quien administra la instalación",
	"POST /api/v1/instance/app-reviews/{id}/restore":                "devuelve una aplicación retirada; solo quien administra la instalación",
	"POST /api/v1/instance/app-reviews/withdraw":                    "retira una aplicación de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/health":                                   "comprobaciones de la instalación entera; solo quien la administra",
	"GET /api/v1/instance/support":                                  "informe de soporte de la instalación entera; solo quien la administra",
	"GET /api/v1/instance/integrity":                                "comprueba los proyectos y archivos de toda la instalación; solo quien la administra",
	"POST /api/v1/instance/integrity":                               "arranca la comprobación de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/integrity/last":                           "la última comprobación de toda la instalación; solo quien la administra",
	"POST /api/v1/instance/mail-test":                               "prueba el correo de la instalación y se lo manda a quien lo pide; solo quien la administra",
	"GET /api/v1/instance/jobs":                                     "colas de fondo de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/inactive-accounts":                        "las cuentas inactivas de toda la instalación; solo quien la administra",
	"POST /api/v1/instance/inactive-accounts/disable":               "desactiva cuentas inactivas de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/inactive-accounts/policy":                 "enciende o apaga la desactivación automática en toda la instalación; solo quien la administra",
	"GET /api/v1/instance/signin-notice":                            "el aviso de la pantalla de entrada de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/signin-notice":                            "cambia lo que ve cualquiera al entrar; solo quien administra la instalación",
	"GET /api/v1/instance/usage":                                    "el informe de uso de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/metering":                                 "la medición de uso de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/announcement":                             "el aviso de toda la instalación, el mismo que sale arriba de las páginas",
	"PUT /api/v1/instance/announcement":                             "publica el aviso de toda la instalación; solo quien la administra",
	"DELETE /api/v1/instance/announcement":                          "quita el aviso de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/alerts":                                   "qué comprobaciones de la instalación avisan y a quién; solo quien la administra",
	"PUT /api/v1/instance/alerts/{key}":                             "cambia quién se entera de lo que falla en toda la instalación; solo quien la administra",
	"DELETE /api/v1/instance/alerts/{key}":                          "devuelve los avisos de una comprobación de la instalación a lo de fábrica; solo quien la administra",
	"GET /api/v1/instance/limits":                                   "los límites de peticiones son de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/limits/{key}":                             "cambia un límite de toda la instalación; solo quien la administra",
	"DELETE /api/v1/instance/limits/{key}":                          "devuelve un límite de toda la instalación a la configuración; solo quien la administra",
	"GET /api/v1/instance/caps":                                     "topes de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/caps":                                     "endurece los topes de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/maintenance":                              "el mantenimiento es de toda la instalación; solo quien la administra",
	"PUT /api/v1/instance/maintenance":                              "pone en solo lectura toda la instalación; solo quien la administra",
	"DELETE /api/v1/instance/maintenance":                           "quita el mantenimiento de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/accounts":                                 "las cuentas de toda la instalación y con qué entra cada una; solo quien la administra",
	"POST /api/v1/instance/accounts/{handle}/disable":               "desactiva cualquier cuenta de la instalación; solo quien la administra",
	"POST /api/v1/instance/accounts/{handle}/enable":                "reactiva cualquier cuenta de la instalación; solo quien la administra",
	"GET /api/v1/instance/registration":                             "quién puede crear una cuenta en la instalación; solo quien la administra",
	"PUT /api/v1/instance/registration":                             "cierra las altas de toda la instalación; solo quien la administra",
	"GET /api/v1/instance/organizations":                            "todas las organizaciones de la instalación; solo quien la administra",
	"GET /api/v1/instance/organizations/{org}/quotas":               "las cuotas que fija quien administra la instalación, de cualquier organización",
	"PUT /api/v1/instance/organizations/{org}/quotas/{resource}":    "fija una excepción de cuota; solo quien administra la instalación",
	"DELETE /api/v1/instance/organizations/{org}/quotas/{resource}": "quita una excepción de cuota; solo quien administra la instalación",
	"PUT /api/v1/instance/organizations/{org}/plan":                 "pone a una organización en un plan; solo quien administra la instalación",
	"POST /api/v1/instance/jobs/retry":                              "reintenta trabajos descartados de toda la instalación; solo quien la administra",
	"GET /api/v1/agents/{handle}/usage":                             "el agente es de una persona o de una organización; quién lo ve lo decide la regla de administrarlo",
	"GET /api/v1/apps/{client}/usage":                               "total de una aplicación, que no es de la organización de la dirección; solo para su dueña",
}

// Pattern es la ruta de la API que casaría con esta petición («POST /api/v1/…»), o "" si no hay ninguna. Para las puertas que van
// delante de la API y aún no tienen r.Pattern.
func (a *API) Pattern(r *http.Request) string {
	_, pattern := a.mux.Handler(r)
	return pattern
}

// ScopeKind es cómo se atiende una petición de la API respecto de las organizaciones.
type ScopeKind int

const (
	ScopeNone        ScopeKind = iota // sin datos de organización, o una ruta que no existe: no ve ninguna
	ScopePinned                       // de la organización que nombra la dirección
	ScopeMaintenance                  // cruza organizaciones (crossOrg)
)

// Scope clasifica una petición de la API para el modo cloud. Lo que no es de una organización ni está declarado en crossOrg
// no ve nada: una ruta nueva sin clasificar falla cerrada, no abierta.
func (a *API) Scope(r *http.Request) (kind ScopeKind, slug, why string) {
	if slug, ok := PinnedOrg(r.URL.Path); ok {
		return ScopePinned, slug, ""
	}
	_, pattern := a.mux.Handler(r)
	if why, ok := crossOrg[pattern]; ok {
		return ScopeMaintenance, "", why
	}
	return ScopeNone, "", ""
}
