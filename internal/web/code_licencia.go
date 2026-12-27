package web

import (
	"context"
	"strings"

	"jighub/internal/licencia"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// resumenDeLicencia es nil si rel no es un archivo de licencia de la raíz o su texto no es, casi letra por letra, el de una
// conocida: de una con cambios no se resume nada.
func (s *Server) resumenDeLicencia(ctx context.Context, p store.Project, tx uint64, rel, hash string) *vbase.LicenciaResumenVM {
	if strings.Contains(rel, "/") || hash == "" {
		return nil
	}
	if _, ok := licencia.ElegirArchivo([]string{rel}); !ok {
		return nil
	}
	r, err := memo(s.cache, "licencia-texto:"+s.llave(ctx, p)+":"+hash, forever, func() (licencia.Resultado, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, 256<<10)
		if err != nil {
			return licencia.Resultado{}, err
		}
		return licencia.Detectar(data), nil
	})
	if err != nil || r.Nivel != licencia.Exacta {
		return nil
	}
	resumen, ok := licencia.Resume(ctx, r.SPDX)
	if !ok {
		return nil
	}
	return &vbase.LicenciaResumenVM{Nombre: r.Nombre, Resumen: resumen}
}
