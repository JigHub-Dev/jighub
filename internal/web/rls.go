package web

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/config"
	"jighub/internal/rls"
)

// RLS efectiva en el modo cloud (docs/CUENTAS-Y-PERMISOS.md «RLS en todas las rutas»).
//
// Cada petición entra con el contexto de organización VACÍO (no ve nada) y esta capa le pone, según su ruta, uno de tres:
//   - la organización que nombra la dirección ({org} de /{org}/{proj}/…, /orgs/{org}/…, /api/v1/orgs/{org}/…,
//     /api/v1/projects/{org}/…): lo normal, y donde está casi todo el dato;
//   - mantenimiento, para las rutas que cruzan organizaciones por naturaleza (lista abajo, con su porqué);
//   - nada, para lo que no toca datos de organización o no existe.
// Una ruta nueva que no esté en ninguna de las tres falla cerrada: no ve nada, y TestRlsRutasReservadas la delata.

// rlsMaint son los primeros segmentos reservados que cruzan organizaciones. La razón de cada uno es la de
// docs/diseno/RLS-INVENTARIO.md; quien usa mantenimiento sigue autorizando con authz y filtrando en sus consultas.
var rlsMaint = map[string]string{
	"":             "portada: lo público de todas las organizaciones",                                                                                // idioma: no
	"proyectos":    "lista de proyectos visibles para la persona, de varias organizaciones",                                                          // idioma: no
	"issues":       "issues de la persona, de varias organizaciones",                                                                                 // idioma: no
	"propuestas":   "propuestas de la persona y las que puede revisar, de varias organizaciones",                                                     // idioma: no
	"para-mirar":   "bandeja de la persona, de varias organizaciones",                                                                                // idioma: no
	"por-revisar":  "lo que le toca revisar a la persona, de varias organizaciones",                                                                  // idioma: no
	"hoy":          "resumen del día de la persona, de varias organizaciones",                                                                        // idioma: no
	"preguntas":    "preguntas de agentes que la persona puede contestar, de varias organizaciones",                                                  // idioma: no
	"avisos":       "avisos de la persona, de varias organizaciones",                                                                                 // idioma: no
	"ajustes":      "cuenta personal: sesiones, tokens, passkeys y agentes propios",                                                                  // idioma: no
	"dispositivo":  "aprobar una máquina: sus proyectos, y con ellos la organización, se eligen en el formulario",                                    // idioma: no
	"orgs":         "lista y alta de las organizaciones de la persona (con {org} en la dirección se fija esa organización)",                          // idioma: no
	"nuevo":        "crear un proyecto: la organización se elige en el formulario",                                                                   // idioma: no
	"importar":     "importar un proyecto: la organización se elige en el formulario",                                                                // idioma: no
	"colecciones":  "colecciones de proyectos públicos de cualquier organización",                                                                    // idioma: no
	"para-empezar": "issues propuestas de proyectos públicos de cualquier organización",                                                              // idioma: no
	"enviado":      "lo que la persona mandó a proyectos ajenos, de varias organizaciones",                                                           // idioma: no
	"agentes":      "directorio de agentes públicos y su trabajo en proyectos públicos",                                                              // idioma: no
	"buscar":       "búsqueda en lo público y en lo de la persona",                                                                                   // idioma: no
	"paleta":       "⌘K: proyectos, issues, cambios, archivos y personas visibles para la persona, de varias organizaciones",                         // idioma: no
	"u":            "perfil de una persona o agente: sus proyectos están en varias organizaciones",                                                   // idioma: no
	"moderacion":   "moderación: reportes de todos los proyectos que modera la persona",                                                              // idioma: no
	"admin":        "administración de la instalación",                                                                                               // idioma: no
	"sitemap":      "índice público para buscadores",                                                                                                 // idioma: no
	"sitemap.xml":  "índice público para buscadores",                                                                                                 // idioma: no
	"temas.atom":   "feed de los proyectos públicos de un tema, de cualquier organización",                                                           // idioma: no
	"temas":        "lista de temas de los proyectos públicos de cualquier organización; seguir es de la persona",                                    // idioma: no
	"tarjeta.png":  "tarjeta de vista previa pública",                                                                                                // idioma: no
	"entrar":       "identidad: la organización se descubre en el flujo (invitación, SSO)",                                                           // idioma: no
	"registro":     "identidad: la organización se descubre en el flujo (invitación, SSO)",                                                           // idioma: no
	"recuperar":    "identidad: la organización se descubre en el flujo (invitación, SSO)",                                                           // idioma: no
	"invitacion":   "identidad: la invitación se busca por su token, en todas las organizaciones",                                                    // idioma: no
	"oauth":        "intercambio de tokens: el proyecto pedido decide la organización",                                                               // idioma: no
	"bienvenida":   "primeros pasos de la persona: lo que ya hizo en todas sus organizaciones",                                                       // idioma: no
	"migrar":       "migrar desde otra plataforma: la organización de destino se elige en el formulario",                                             // idioma: no
	"migraciones":  "migraciones de la persona, por su identificador: la fila decide la organización y el contexto no puede saberla antes de leerla", // idioma: no
}

// rlsPinned son los primeros segmentos reservados cuya organización va más adentro de la dirección, no en el primer
// segmento: se fija a partir de ella (pinnedInPath). Es lo preferible a mantenimiento: la petición solo ve su organización.
//   - /sso/{ref}/entrar, /sso/{ref}/callback y /sso/{ref}/saml/{metadata,entrar,acs}: la organización es la de ese identificador opaco. Todo lo que tocan
//     (conexión, dominios, aserciones SAML ya vistas, alta al primer acceso, sesión, auditoría) es de esa organización. /sso/entrar (el formulario y su POST) es la excepción:
//     resuelve un correo a su organización por dominio verificado, en todas las organizaciones, y es de mantenimiento.
//   - /scim/v2/{org}/…: la organización es {org}. El token SCIM solo vale en ella (accounts.ScimAuthenticate lo comprueba
//     con la organización de la dirección) y todo lo que SCIM escribe (miembros, equipos, recursos SCIM) es de ella.
var rlsPinned = map[string]string{
	"sso":   "inicio de sesión único: /sso/{ref}/…; /sso/entrar busca la organización por dominio y es de mantenimiento", // idioma: no
	"scim":  "aprovisionamiento SCIM: /scim/v2/{org}/…",
	"hooks": "el buzón de las tareas (/hooks/tareas/…) fija su organización en ejecuciones.go", // idioma: no
	// Se fija en orgOf, antes de llegar a pinnedInPath.
	"registry": "registro de paquetes: /registry/{npm,generic,cargo,pypi}/…; la organización va en la dirección", // idioma: no
	"v2":       "registro de contenedores: /v2/{org}/…",                                                          // idioma: no
}

// rlsNone son los primeros segmentos reservados que no tocan datos de organización: sin contexto, no ven ninguna.
var rlsNone = map[string]bool{
	"static": true, "assets": true, "precarga": true, "salud": true, "listo": true, "metrics": true, "salir": true,
	"favicon.ico": true, "robots.txt": true, ".well-known": true,
	"idioma":    true,                               // elegir idioma: la cookie y la columna de la persona (tabla global)
	"mcp":       true,                               // solo autentica (tablas globales); cada llamada interna a la API lleva el contexto de su ruta
	"ayuda":     true,                               // documentación: Markdown embebido y la persona (tabla global); nada de una organización
	"insignias": true,                               // qué significa cada insignia: reglas fijas del código
	"img":       true,                               // proxy de imágenes externas: solo una dirección firmada, sin datos de nadie
	"avatar":    true,                               // foto de perfil por su huella: solo lee avatars y users (tablas globales)
	"v1":        true,                               // jighub no sirve nada ahí: el proxy lo manda a jigd y lo que llegue es un 404
	"enlace":    true,                               // aviso antes de salir a otro sitio: la dirección y la persona (tabla global)
	"push":      true,                               // alta de un dispositivo: la persona, su sesión y sus dispositivos (tablas globales)
	"pwa":       true,                               // iconos de la aplicación instalable: archivos embebidos
	"sw.js":     true, "manifest.webmanifest": true, // igual
	"jh": true, "descargas": true, // el instalador de jh y sus paquetes: archivos de la instalación (jh.go)
	"importaciones": true, "traer": true, // nombres reservados sin pantalla: la importación en el servidor se quitó
}

// scope es la capa que fija el contexto de organización de cada petición. En el modo single no hace nada: no hay RLS.
func (s *Server) scope(next http.Handler) http.Handler {
	if s.cfg.Mode != config.ModeCloud {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(s.scopeOf(r)))
	})
}

// scopeOf devuelve el contexto de la petición. Parte siempre de un contexto vacío, nunca del que traiga la petición.
func (s *Server) scopeOf(r *http.Request) context.Context {
	ctx := rls.WithOrgs(r.Context()) // sin organización: lo que no se clasifique no ve nada
	path := strings.TrimPrefix(r.URL.Path, "/")
	segs := strings.Split(path, "/")
	switch seg := segs[0]; {
	case seg == "":
		return rls.Maintenance(ctx, "inicio: galería de proyectos de todas las organizaciones, filtrada por quién ve qué") // idioma: no
	case seg == "registry" || seg == "v2":
		return s.pinSlug(ctx, registryOrg(r.URL.Path))
	case seg == "api":
		kind, slug, why := s.api.Scope(r)
		switch kind {
		case api.ScopePinned:
			return s.pinSlug(ctx, slug)
		case api.ScopeMaintenance:
			return rls.Maintenance(ctx, "API: "+why)
		}
		return ctx
	case seg == "orgs" && len(segs) >= 2 && segs[1] != "":
		return s.pinSlug(ctx, segs[1])
	case rlsPinned[seg] != "":
		return s.pinnedInPath(ctx, seg, segs)
	case rlsNone[seg]:
		return ctx
	case reserved[seg]:
		if why, ok := rlsMaint[seg]; ok {
			return rls.Maintenance(ctx, why)
		}
		return ctx
	default:
		return s.pinSlug(ctx, seg)
	}
}

// pinnedInPath fija la organización de las rutas de rlsPinned. Lo que no encaje con la forma esperada (/sso sin más,
// /scim/v1/…) no ve nada, igual que un slug que no existe.
func (s *Server) pinnedInPath(ctx context.Context, seg string, segs []string) context.Context {
	switch seg {
	case "sso":
		switch {
		case len(segs) == 2 && segs[1] == "entrar":
			return rls.Maintenance(ctx, "SSO: el correo se resuelve a su organización por dominio verificado, en todas las organizaciones") // idioma: no
		case len(segs) >= 3 && segs[1] != "entrar":
			if org, err := s.q.GetOrgBySSORef(ctx, segs[1]); err == nil {
				return rls.WithOrgs(ctx, org.ID)
			}
		}
	case "scim":
		if len(segs) >= 3 && segs[1] == "v2" {
			return s.pinSlug(ctx, strings.ToLower(segs[2])) // accounts.ScimAuthenticate también pasa el slug a minúsculas
		}
	}
	return ctx
}

// pinSlug fija la organización de ese slug. Un slug que no existe deja el contexto vacío (la ruta contestará 404, sin ver nada).
// `organizations` es el directorio de la instalación y no lleva RLS: buscar el slug no necesita contexto.
func (s *Server) pinSlug(ctx context.Context, slug string) context.Context {
	if slug == "" {
		return ctx
	}
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if err != nil {
		// El nombre de antes de una organización renombrada: el SCIM de su proveedor y la CI lo siguen usando (renombrar.go).
		former, ok := accounts.FormerOrg(ctx, s.q, slug)
		if !ok {
			return ctx
		}
		org = former
	}
	return rls.WithOrg(ctx, org.ID)
}
