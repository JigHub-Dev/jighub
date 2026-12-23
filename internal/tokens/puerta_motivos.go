package tokens

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// Lo que se le cuenta a quien queda frenado (puerta.go): todos los motivos, no solo el primero, en la respuesta del
// intercambio (`jighub_frenos`) y en `GET …/land-status`.

// Vetos pregunta a todos los frenos y devuelve todo lo que se opone. Las reglas de troncos solo entran si no dejan ninguno.
func (e *Exchanger) Vetos(ctx context.Context, actor authz.Actor, p store.Project) []Veto {
	ahora := e.now()
	var out []Veto
	for _, f := range e.Frenos {
		v, err := f(ctx, actor, p, ahora)
		if err != nil {
			slog.WarnContext(ctx, "puerta de entrada: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
			v = &Veto{Motivo: "No se pudo comprobar si ahora se puede entrar. Vuelve a intentarlo en unos minutos."}
		}
		if v != nil {
			out = append(out, *v)
		}
	}
	if len(out) == 0 {
		if land, v := e.landScopes(ctx, actor, p, nil); v != nil && len(land) == 0 {
			out = append(out, *v)
		}
	}
	return out
}

// Frenado es por qué en un proyecto de jig no se da `land` ahora.
type Frenado struct {
	Project string     `json:"project"` // nombre en jig
	Reason  string     `json:"reason"`
	Until   *time.Time `json:"until,omitempty"` // cuándo vuelve a poder; falta si no se sabe
}

// frenados dice, de los proyectos de `names` donde `actor` entraría por sus permisos, por qué ahora no.
func (e *Exchanger) frenados(ctx context.Context, actor authz.Actor, names []string) ([]Frenado, error) {
	if len(e.Frenos) == 0 && len(e.Troncos) == 0 || len(names) == 0 {
		return nil, nil
	}
	projects, err := e.az.ReadableProjects(ctx, actor)
	if err != nil {
		return nil, err
	}
	var out []Frenado
	for _, p := range projects {
		if !slices.Contains(names, p.JigdProject) || !e.az.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
			continue
		}
		for _, v := range e.Vetos(ctx, actor, p) {
			out = append(out, frenado(p, v))
		}
	}
	return out, nil
}

func frenado(p store.Project, v Veto) Frenado {
	f := Frenado{Project: p.JigdProject, Reason: v.Motivo}
	if !v.Hasta.IsZero() {
		f.Until = &v.Hasta
	}
	return f
}

// hasLand dice si entre los alcances hay `land` en ese proyecto, entero o en algún tronco.
func hasLand(scopes []string, name string) bool {
	return slices.ContainsFunc(scopes, func(s string) bool {
		n, op, _, ok := scope.Parse(s)
		return ok && n == name && op == scope.Land
	})
}

// landCandidates son los proyectos por los que hay que preguntar: los que se pidieron con `land` y los que salen solo de lectura.
func landCandidates(requested string, allowed []string) []string {
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	all := strings.Fields(requested)
	for _, s := range allowed {
		if name, op, _, ok := scope.Parse(s); ok && op == scope.Read && !hasLand(allowed, name) {
			add(name)
		}
	}
	for _, s := range all {
		if name, op, _, ok := scope.Parse(s); ok && op == scope.Land && !hasLand(allowed, name) {
			add(name)
		}
	}
	return out
}

// sinFrenados quita de lo pedido el `land` que un freno cerró, para que el resto (leer) se siga dando. Si no quedara nada se
// deja como estaba: un `scope` vacío significa «todo», y así la respuesta es el error con sus motivos.
func sinFrenados(requested string, stopped []Frenado) string {
	if len(stopped) == 0 {
		return requested
	}
	var out []string
	for _, s := range strings.Fields(requested) {
		name, op, _, ok := scope.Parse(s)
		if s == scope.All(scope.Land) || ok && op == scope.Land && slices.ContainsFunc(stopped, func(f Frenado) bool { return f.Project == name }) {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return requested
	}
	return strings.Join(out, " ")
}

// motivos junta las frases distintas, para un mensaje de error.
func motivos(stopped []Frenado) string {
	var out []string
	for _, f := range stopped {
		if !slices.Contains(out, f.Reason) {
			out = append(out, f.Reason)
		}
	}
	return strings.Join(out, " ")
}
