package web

import (
	"context"
	"testing"

	"jighub/internal/fragmentos"
	"jighub/internal/web/vistas/vbase"
)

// Un fragmento se ve con los mismos visores que el código.
func TestFragmentoConVisores(t *testing.T) {
	f := fragmentos.Fragment{Key: "k", Files: []fragmentos.File{
		{Name: "openapi.yaml", Content: "openapi: 3.0.0\npaths:\n  /a:\n    get: {responses: {\"200\": {description: ok}}}\n"},
		{Name: "pieza.stl", Content: "solid x\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid x\n"},
	}}
	s := &Server{}
	for i, kind := range []vbase.FileKind{vbase.KindAPI, vbase.KindSTL} {
		vm := s.fragmentFileVM(context.Background(), f, i, false, 1, "", vbase.TableQuery{})
		if vm.Visor == nil || vm.Visor.Kind != kind || !vm.Switch {
			t.Errorf("%s: %+v", f.Files[i].Name, vm)
		}
	}
}
