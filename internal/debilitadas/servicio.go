package debilitadas

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/tapado"
)

// Lector es lo que se le pide a jig (jigd.Client).
type Lector interface {
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// maxArchivos son los archivos con pruebas que se leen de un cambio.
const maxArchivos = 200

// DeCambio mira las pruebas de @tx. rutas son las que el cambio toca (basta para no preguntar nada si ninguna puede traer
// pruebas); vacías si no se saben. El resultado no cambia nunca para el mismo @N y las mismas Rules: se puede guardar.
func DeCambio(ctx context.Context, jd Lector, project string, tx uint64, rutas []string) (Resultado, error) {
	vacio := Resultado{Avisos: []Aviso{}}
	if tx == 0 || len(rutas) > 0 && !slices.ContainsFunc(rutas, Mira) {
		return vacio, nil
	}
	d, err := jd.DiffRange(ctx, project, tx-1, tx, "", true)
	if err != nil {
		return vacio, err
	}
	var archivos []Archivo
	// incompleto: quedó algo sin leer (demasiados archivos, uno enorme o retirado). Entonces ninguna prueba se da por
	// borrada, que podría estar ahí.
	leidos, incompleto := 0, false
	for _, f := range d.Files {
		a := Archivo{Path: f.Path, OldPath: f.OldPath}
		antes := cmp.Or(f.OldPath, f.Path)
		if f.Binary || !Mira(f.Path) && !Mira(antes) {
			// El código borrado importa aunque no traiga pruebas: con él se van las suyas sin que sea debilitar.
			if f.Op == "delete" {
				archivos = append(archivos, a)
			}
			continue
		}
		if leidos >= maxArchivos {
			incompleto = true
			continue
		}
		leidos++
		var err error
		if f.Op != "add" {
			a.Old, _, err = jd.ReadFile(ctx, project, tx-1, antes, maxArchivo)
		}
		if err == nil && f.Op != "delete" {
			a.New, _, err = jd.ReadFile(ctx, project, tx, f.Path, maxArchivo)
		}
		var enorme *jigd.ContentTooLarge
		if errors.As(err, &enorme) || jigd.IsMissing(err) {
			incompleto = true
			continue
		} else if err != nil {
			return vacio, err
		}
		archivos = append(archivos, a)
	}
	res := Analizar(archivos)
	if incompleto {
		res.Avisos = slices.DeleteFunc(res.Avisos, func(a Aviso) bool { return a.Clase == Borrada })
	}
	for i := range res.Avisos {
		res.Avisos[i].Prueba, res.Avisos[i].Ruta = tapado.Texto(res.Avisos[i].Prueba), tapado.Texto(res.Avisos[i].Ruta)
	}
	return res, nil
}
