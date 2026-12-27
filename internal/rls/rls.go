// Package rls pone el aislamiento por organización (Row Level Security de PostgreSQL) en todas las rutas del modo cloud.
//
// La idea: el contexto de la petición (context.Context) lleva a qué organización pertenece lo que se pide, o que es un camino
// de mantenimiento. Cada vez que el pool entrega una conexión a una consulta, el gancho de Install copia ese contexto a la
// sesión de PostgreSQL (`jighub.org_id`, `jighub.org_ids`, `jighub.bypass`), y las políticas `jighub_rls_ok(org_id)` de las
// tablas hacen el resto. Así las consultas de cualquier área, sin reescribirlas, quedan bajo la política.
//
// Garantías (docs/DECISIONES.md «RLS efectiva»):
//   - Toda adquisición de conexión reescribe los tres valores, también la que no trae contexto (los deja vacíos): el contexto
//     de una petición no puede pasar a la siguiente porque no hay nada que «limpiar».
//   - Sin contexto no se ve nada: una consulta sin organización devuelve 0 filas, no todas.
//   - Mantenimiento es una decisión explícita en el código (Maintenance), nunca el valor por omisión.
//
// Amenaza que cubre: errores de la aplicación (una consulta sin filtro de organización, un manejador que trabaja con el
// proyecto equivocado). No cubre SQL inyectado ni código propio malicioso: ese puede fijar `jighub.bypass` por su cuenta.
package rls

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
)

type ctxKey struct{}

// Scope es lo que una petición puede ver. El valor vacío no ve nada.
type Scope struct {
	// Org es la organización de lo que se pide (uuid.Nil: ninguna).
	Org uuid.UUID
	// Extra son organizaciones adicionales, para el caso raro de una operación que toca dos (copiar entre organizaciones).
	Extra []uuid.UUID
	// Maintenance abre todas las organizaciones. Solo para los caminos que cruzan organizaciones por naturaleza.
	Maintenance bool
	// Why dice por qué es de mantenimiento (se ve en los registros y en las pruebas).
	Why string
}

// None dice si el contexto no ve ninguna organización.
func (s Scope) None() bool { return !s.Maintenance && s.Org == uuid.Nil && len(s.Extra) == 0 }

// Orgs son las organizaciones que ve el contexto, sin repetir y en orden estable.
func (s Scope) Orgs() []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, o := range append([]uuid.UUID{s.Org}, s.Extra...) {
		if o != uuid.Nil && !seen[o] {
			seen[o] = true
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// Covers dice si lo que ve s incluye lo que ve other: una consulta de other puede ir por una conexión fijada con s.
func (s Scope) Covers(other Scope) bool {
	if s.Maintenance {
		return true
	}
	if other.Maintenance {
		return false
	}
	mine := s.Orgs()
	for _, o := range other.Orgs() {
		if !slices.Contains(mine, o) {
			return false
		}
	}
	return true
}

// settings son los tres valores de sesión que corresponden al contexto: org_id (una sola organización), org_ids (varias,
// separadas por comas) y bypass.
func (s Scope) settings() (org, orgs, bypass string) {
	bypass = "off"
	if s.Maintenance {
		bypass = "on"
	}
	all := s.Orgs()
	switch len(all) {
	case 0:
	case 1:
		org = all[0].String()
	default:
		ids := make([]string, len(all))
		for i, o := range all {
			ids[i] = o.String()
		}
		orgs = strings.Join(ids, ",")
	}
	return org, orgs, bypass
}

// key identifica el estado de sesión que el contexto produce; sirve para no repetir el SET en la misma conexión.
func (s Scope) key() string {
	org, orgs, bypass := s.settings()
	return org + "|" + orgs + "|" + bypass
}

// Same dice si las dos dejan la conexión viendo exactamente lo mismo.
func (s Scope) Same(other Scope) bool { return s.key() == other.key() }

// From devuelve el contexto de organización de ctx (el vacío si no hay).
func From(ctx context.Context) Scope {
	s, _ := ctx.Value(ctxKey{}).(Scope)
	return s
}

// WithOrg fija la organización de lo que se atiende. Sustituye cualquier contexto anterior, también el de mantenimiento:
// estrechar siempre es seguro.
func WithOrg(ctx context.Context, org uuid.UUID) context.Context {
	return context.WithValue(ctx, ctxKey{}, Scope{Org: org})
}

// WithOrgs fija varias organizaciones (una operación que toca dos, por ejemplo copiar entre ellas).
func WithOrgs(ctx context.Context, orgs ...uuid.UUID) context.Context {
	s := Scope{}
	if len(orgs) > 0 {
		s.Org, s.Extra = orgs[0], orgs[1:]
	}
	return context.WithValue(ctx, ctxKey{}, s)
}

// Maintenance marca ctx como camino que cruza organizaciones. why es obligatorio en la práctica: una frase que diga por qué
// ese camino no puede tener una sola organización (aparece en docs/diseno/RLS-INVENTARIO.md). Quien lo usa sigue obligado a
// filtrar y a autorizar por su cuenta (authz): la política no lo hará por él.
func Maintenance(ctx context.Context, why string) context.Context {
	return context.WithValue(ctx, ctxKey{}, Scope{Maintenance: true, Why: why})
}

// Pin devuelve la petición con la organización fijada. Para rutas que descubren su organización por otro medio que la
// dirección (un token SCIM, un dominio verificado de SSO): llamarlo antes de tocar datos.
func Pin(r *http.Request, org uuid.UUID) *http.Request {
	return r.WithContext(WithOrg(r.Context(), org))
}
