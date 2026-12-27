package accounts

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// La comparación entre lo que jig tiene y lo que jighub registró la hace un trabajo aparte, nunca una petición: entrar, pedir un
// token y leer usan la marca «en duda» que deja. Si jig no contesta se queda la última comparación buena.

// compareTimeout es lo más que dura una ronda.
const compareTimeout = 2 * time.Minute

// jigLister es lo que el Sink puede decir de una vez: qué proyectos tiene jig y, si los da, sus identificadores.
type jigLister interface {
	ListProjects(ctx context.Context) (names []string, ids map[string]string, err error)
}

// jigPrints es la huella de cada nombre registrado. Con un jig que da identificadores basta `projects`, una llamada: solo se
// pregunta además (`project_info`) por lo que falta anotar o no cuadra. Sin ellos, `project_info` de cada uno. listed son los
// proyectos que jig tiene (nil: no se sabe).
func (s *Service) jigPrints(ctx context.Context, names []string, rows map[string][]store.Project) (prints map[string]JigPrint, listed []string, err error) {
	var ids map[string]string
	if l, ok := s.Sink.(jigLister); ok {
		if listed, ids, err = l.ListProjects(ctx); err != nil {
			return nil, nil, fmt.Errorf("no se pudo leer qué proyectos tiene jig: %w", err) // idioma: no
		}
	}
	prints = map[string]JigPrint{}
	// En orden al azar: si el plazo de la ronda no da para todos, no se quedan siempre los mismos sin mirar.
	order := slices.Clone(names)
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	for _, name := range order {
		if listed != nil && !slices.Contains(listed, name) {
			continue // jig no lo tiene: no hay con qué comparar
		}
		id := ids[name]
		settled := id != "" && !slices.ContainsFunc(rows[name], func(p store.Project) bool {
			return p.JigdDoubtMs != nil || p.JigdProjectID == nil || *p.JigdProjectID != id
		})
		if settled {
			prints[name] = JigPrint{ID: id}
			continue
		}
		pr, ferr := s.jigPrint(ctx, name)
		switch {
		case ferr == nil:
			prints[name] = pr
		case ctx.Err() != nil: // se acabó el plazo de la ronda, no el de este proyecto
			return prints, listed, fmt.Errorf("la comparación no acabó a tiempo; el resto queda como estaba: %w", ferr) // idioma: no
		default: // este no contestó (o tardó de más): queda como estaba y se sigue con los demás
			err = fmt.Errorf("proyecto de jig %q: %w", name, ferr) // idioma: no
		}
	}
	return prints, listed, err
}

// CompareWithJig es una ronda: compara cada fila con lo que jig tiene y marca las que no cuadran. Devuelve los proyectos que jig
// dijo tener (nil si no los dijo).
func (s *Service) CompareWithJig(ctx context.Context) ([]string, error) {
	if _, ok := s.Sink.(jigIdentity); !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "identidad en jig: comparar todos los registrados"), compareTimeout) // idioma: no
	defer cancel()
	// Las filas se leen antes que jig: una que se registre mientras tanto no se juzga con un dato anterior a ella.
	all, err := s.q.ListAllProjects(ctx)
	if err != nil {
		return nil, err
	}
	rows, names := map[string][]store.Project{}, []string{}
	for _, p := range all {
		if Replaced(p.JigdProject) {
			continue
		}
		if rows[p.JigdProject] == nil {
			names = append(names, p.JigdProject)
		}
		rows[p.JigdProject] = append(rows[p.JigdProject], p)
	}
	prints, listed, err := s.jigPrints(ctx, names, rows)
	errs := []error{err}
	for _, name := range names {
		if jerr := s.judge(context.WithoutCancel(ctx), name, rows[name], prints[name]); jerr != nil && !isInDoubt(jerr) {
			errs = append(errs, jerr)
		}
	}
	return listed, errors.Join(errs...)
}
