package conv

// Las referencias de una página se preguntan de una vez: una consulta por proyecto y tipo de sujeto (Kind.Found), no una o dos
// por referencia. Un tipo sin Found se sigue preguntando uno por uno.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/antes"
)

// FoundByNumber arma un Kind.Found de claves numéricas: number entiende cada clave y read lee de una vez los títulos de las que
// existen. Las que no se entienden no existen.
func FoundByNumber[N comparable](keys []string, number func(string) (N, bool), read func([]N) (map[N]string, error)) (map[string]string, error) {
	var numbers []N
	for _, key := range keys {
		if n, ok := number(key); ok {
			numbers = append(numbers, n)
		}
	}
	out := make(map[string]string, len(numbers))
	if len(numbers) == 0 {
		return out, nil
	}
	titles, err := read(numbers)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if n, ok := number(key); ok {
			if title, ok := titles[n]; ok {
				out[key] = title
			}
		}
	}
	return out, nil
}

// askKey es un grupo de lo que se busca: las claves de un tipo en un proyecto.
type askKey struct {
	project uuid.UUID
	kind    string
}

// ask son las claves de un grupo, sin repetir, y el contexto con el que se leen (el de la organización de su proyecto).
type ask struct {
	ctx  context.Context
	keys []string
	seen map[string]bool
}

type asks map[askKey]*ask

func (a asks) add(ctx context.Context, project uuid.UUID, kind, key string) {
	g := askKey{project, kind}
	x := a[g]
	if x == nil {
		x = &ask{ctx: ctx, seen: map[string]bool{}}
		a[g] = x
	}
	if !x.seen[key] {
		x.seen[key] = true
		x.keys = append(x.keys, key)
	}
}

// titles son los títulos de lo pedido, cada clave con su tipo tal cual; lo que no existe o no tiene título queda vacío.
func (s *Service) titles(want asks) map[askKey]map[string]string {
	out := make(map[askKey]map[string]string, len(want))
	for g, a := range want {
		k, ok := s.KindOf(g.kind)
		if !ok {
			continue
		}
		if k.Found != nil {
			out[g], _ = k.Found(a.ctx, s.q, g.project, a.keys)
			continue
		}
		if k.Title != nil {
			m := make(map[string]string, len(a.keys))
			for _, key := range a.keys {
				m[key] = k.Title(a.ctx, s.q, g.project, key)
			}
			out[g] = m
		}
	}
	return out
}

// hit es a dónde apunta una referencia que existe.
type hit struct {
	kind  Kind
	title string
}

// targets es target para muchas claves de un proyecto a la vez, con sus títulos: el mismo orden (un `#7` que no es un issue se
// busca como propuesta). Las que no existen, o no se pudieron leer, no vienen.
func (s *Service) targets(ctx context.Context, kind string, project uuid.UUID, keys []string) map[string]hit {
	names := []string{kind}
	if kind == "issue" {
		names = append(names, "proposal")
	}
	out := make(map[string]hit, len(keys))
	for _, name := range names {
		k, ok := s.KindOf(name)
		if !ok || len(keys) == 0 {
			continue
		}
		var missing []string
		if k.Found != nil {
			titles, err := k.Found(ctx, s.q, project, keys)
			if err != nil {
				break
			}
			for _, key := range keys {
				if title, ok := titles[key]; ok {
					out[key] = hit{k, title}
				} else {
					missing = append(missing, key)
				}
			}
		} else {
			for _, key := range keys {
				if k.Exists != nil {
					ex, err := k.Exists(ctx, s.q, project, key)
					if err != nil {
						continue
					}
					if !ex {
						missing = append(missing, key)
						continue
					}
				}
				h := hit{kind: k}
				if k.Title != nil {
					h.title = k.Title(ctx, s.q, project, key)
				}
				out[key] = h
			}
		}
		keys = missing
	}
	return out
}

// foreignTarget es un proyecto de otra organización nombrado en un texto y el contexto con el que se lee. Sin proyecto, el
// nombre se queda como texto.
type foreignTarget struct {
	project Project
	ctx     context.Context
}

// foreign busca `org/slug`: vacío si no existe o quien mira no puede leerlo.
func (s *Service) foreign(ctx context.Context, own Project, org, slug string) foreignTarget {
	o, ok, err := orgNamed(ctx, s.q, org)
	if err != nil || !ok {
		return foreignTarget{}
	}
	there := seeing(ctx, o.ID)
	row, err := antes.Project(there, s.q, o.ID, slug)
	if err != nil || !CanRead(there, own.ID, row.ID) { // sin poder leerlo, texto plano
		return foreignTarget{}
	}
	return foreignTarget{project: Project{ID: row.ID, OrgID: row.OrgID, OrgSlug: o.Slug, Slug: row.Slug}, ctx: there}
}
