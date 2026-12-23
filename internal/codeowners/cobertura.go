package codeowners

// Cómo reparte un CODEOWNERS los archivos que hay: cuáles quedan sin responsable, qué reglas no alcanzan ninguno y cuáles
// quedan tapadas por otra posterior.

import "time"

const (
	// maxExamples es cuántas rutas sin responsable se citan.
	maxExamples = 20
	// maxCoverTime es lo que se gasta en repartir: 500 reglas contra cientos de miles de rutas no terminan.
	maxCoverTime = 2 * time.Second
	// cada cuántas rutas se mira el reloj
	clockEvery = 64
)

// Shadow es una regla que alcanza archivos y no decide ninguno: en todos gana una posterior.
type Shadow struct {
	Rule Rule
	By   int // línea de la regla que gana en el primero de ellos
}

// Coverage es el reparto. Con Partial no se miraron todas las rutas: Files y Unowned cuentan las miradas, y Dead y Shadowed
// van vacíos si no se pudo saber.
type Coverage struct {
	Files    int
	Unowned  int
	Examples []string
	Dead     []Rule // no alcanzan ningún archivo
	Shadowed []Shadow
	Partial  bool
}

// Cover reparte paths. De un archivo que no se leyó entero (Cut) no se saca nada.
func (f *File) Cover(paths []string) Coverage { return f.cover(paths, time.Now().Add(maxCoverTime)) }

func (f *File) cover(paths []string, deadline time.Time) Coverage {
	var c Coverage
	if f == nil || f.Cut {
		c.Partial = true
		return c
	}
	wins := make([]bool, len(f.Rules))
	for n, p := range paths {
		if n%clockEvery == 0 && time.Now().After(deadline) {
			c.Partial = true
			return c
		}
		c.Files++
		owned := false
		for i := len(f.Rules) - 1; i >= 0; i-- {
			if f.Rules[i].matches(p) {
				wins[i], owned = true, len(f.Rules[i].Owners) > 0
				break
			}
		}
		if !owned {
			c.Unowned++
			if len(c.Examples) < maxExamples {
				c.Examples = append(c.Examples, p)
			}
		}
	}
	// Las que no ganan ninguna: o no alcanzan nada, o siempre hay otra detrás.
	for i, r := range f.Rules {
		if wins[i] {
			continue
		}
		found := false
		for n, p := range paths {
			if n%clockEvery == 0 && time.Now().After(deadline) {
				c.Partial = true
				return c
			}
			if r.matches(p) {
				winner, _ := f.Match(p)
				c.Shadowed = append(c.Shadowed, Shadow{Rule: r, By: winner.Line})
				found = true
				break
			}
		}
		if !found {
			c.Dead = append(c.Dead, r)
		}
	}
	return c
}
