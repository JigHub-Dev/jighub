package web

import (
	"context"
	"errors"

	"jighub/internal/geojson"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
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
		return vm.Fall("%s", textos.CodigoVerGeoGrande.T(ctx, idioma.Tamano(ctx, vm.Size), idioma.Tamano(ctx, geojson.MaxBytes)))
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
			return vm.Fall("%s", textos.CodigoVerNoSeDibuja.T(ctx, vcodigo.CapitalizeEnd(idioma.Mensaje(ctx, err))))
		}
		return vm.Fall("%s", textos.CodigoVerProblemaYCodigo.T(ctx, jsonProblem(ctx, err)))
	}
	vm.Kind, vm.BState = vbase.KindGeo, vbase.BlameNone
	vm.V.Alt = true
	vm.V.Geo = m
	vm.V.Meta = vbase.PluralIn(ctx, m.Total, textos.CodigoVerElemento, textos.CodigoVerElementos) + " · " + idioma.Tamano(ctx, vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
