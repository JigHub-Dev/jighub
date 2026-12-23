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
	"GET /api/v1/user":                             "la persona autenticada y sus organizaciones",
	"GET /api/v1/agents/{handle}/hours":            "el horario es de la cuenta del agente, no de una organización",
	"GET /api/v1/agents/{handle}/trunks":           "los troncos permitidos son de la cuenta del agente, no de una organización",
	"GET /api/v1/user/notifications":               "avisos de la persona, de todos sus proyectos",
	"GET /api/v1/user/subscriptions":               "lo que la persona sigue o silencia, de todos sus proyectos",
	"GET /api/v1/user/subscriptions/projects":      "proyectos que la persona observa, de varias organizaciones",
	"GET /api/v1/user/limits":                      "topes del agente, que son de su cuenta y no de una organización",
	"GET /api/v1/user/today":                       "resumen del día de la persona, de todos sus proyectos",
	"GET /api/v1/user/topics":                      "temas que sigue la persona",
	"PUT /api/v1/user/topics/{topic}":              "preferencia propia, sin organización",
	"DELETE /api/v1/user/topics/{topic}":           "preferencia propia, sin organización",
	"PUT /api/v1/user/notifications/{id}":          "un aviso propio, del proyecto que sea",
	"GET /api/v1/user/saved-replies":               "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"POST /api/v1/user/saved-replies":              "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"PATCH /api/v1/user/saved-replies/{id}":        "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"DELETE /api/v1/user/saved-replies/{id}":       "respuestas guardadas de la persona: son de la cuenta, no de una organización",
	"GET /api/v1/fragments":                        "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments":                       "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}":                  "fragmentos: son de una persona, no de una organización",
	"PATCH /api/v1/fragments/{key}":                "fragmentos: son de una persona, no de una organización",
	"DELETE /api/v1/fragments/{key}":               "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments/{key}/copy":            "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/versions":         "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/versions/{rev}":   "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/fragments/{key}/comments":         "fragmentos: son de una persona, no de una organización",
	"POST /api/v1/fragments/{key}/comments":        "fragmentos: son de una persona, no de una organización",
	"DELETE /api/v1/fragments/{key}/comments/{id}": "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/users/{user}/fragments":           "fragmentos: son de una persona, no de una organización",
	"GET /api/v1/orgs":                             "organizaciones de la persona",
	"GET /api/v1/projects":                         "proyectos visibles para el token, de varias organizaciones",
	"GET /api/v1/issues":                           "issues asignados o creados por la persona, de varias organizaciones",
	"GET /api/v1/proposals":                        "propuestas de la persona y por revisar, de varias organizaciones",
	"GET /api/v1/search/uses":                      "quién usa un símbolo desde los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/code":                      "código de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/changes":                   "cambios de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/search/issues":                    "issues y propuestas de los proyectos que el token puede leer, de varias organizaciones",
	"GET /api/v1/webhook-event-types":              "catálogo fijo, sin datos de organización",
	"GET /api/v1/user/stars":                       "destacados de la persona, de varias organizaciones",
	"GET /api/v1/users/{user}":                     "perfil de una cuenta: sus proyectos están en varias organizaciones",
	"PUT /api/v1/users/{user}/follow":              "seguir a una cuenta: no es de una organización",
	"DELETE /api/v1/users/{user}/follow":           "dejar de seguir a una cuenta: no es de una organización",
	"GET /api/v1/explore":                          "directorio público de proyectos",
	"GET /api/v1/topics":                           "temas del directorio público",
	"GET /api/v1/collections":                      "colecciones de proyectos públicos",
	"GET /api/v1/collections/{slug}":               "una colección de proyectos públicos",
	"GET /api/v1/starters":                         "issues para empezar de proyectos públicos",
	"GET /api/v1/openapi.json":                     "especificación, sin datos de organización",
	"GET /api/v1/apps":                             "directorio de aplicaciones: las aplicaciones no son de una organización",
	"GET /api/v1/apps/{client}":                    "ficha de una aplicación del directorio",
	"GET /api/v1/user/apps":                        "aplicaciones instaladas en la cuenta de la persona",
	"GET /api/v1/user/usage":                       "uso de los tokens y aplicaciones de la cuenta, en todas sus organizaciones",
	"GET /api/v1/agents/{handle}/usage":            "el agente es de una persona o de una organización; quién lo ve lo decide la regla de administrarlo",
	"GET /api/v1/apps/{client}/usage":              "total de una aplicación, que no es de la organización de la dirección; solo para su dueña",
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
