package web

import (
	"context"
	"errors"

	"jighub/internal/geojson"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// visorGeo dibuja un .geojson en la página (docs/diseno/MAPAS-GEOJSON.md). El archivo es de cualquiera: internal/geojson lo
// acota y aquí solo sale como números en los trazos y como texto en los nombres y las propiedades.
func (s *Server) visorGeo(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= geojson.MaxBytes
		return false
	}
	if vm.Info.Size > geojson.MaxBytes {
		return vm.Fall("El archivo pesa %s: es demasiado grande para dibujarlo (el tope es %s). Se muestran las primeras líneas del código.", vbase.HumanSize(vm.Size), vbase.HumanSize(geojson.MaxBytes))
	}
	key := "mapa:" + s.llave(ctx, p) + ":" + vm.Info.Hash
	m, err := memo(s.cache, key, forever, func() (*geojson.Map, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, geojson.MaxBytes)
		if err != nil {
			return nil, err
		}
		return geojson.Parse(data)
	})
	if err != nil {
		if errors.Is(err, geojson.ErrNotGeoJSON) || errors.Is(err, geojson.ErrSyntax) || errors.Is(err, geojson.ErrTooBig) {
			return vm.Fall("No se puede dibujar: %s Se muestra el código.", vcodigo.CapitalizeEnd(err.Error()))
		}
		return vm.Fall("%s Se muestra el código.", jsonProblem(err))
	}
	vm.Kind, vm.BState = vbase.KindGeo, vbase.BlameNone
	vm.V.Alt = true
	vm.V.Geo = m
	vm.V.Meta = vbase.PluralMiles(m.Total, "elemento", "elementos") + " · " + vbase.HumanSize(vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
