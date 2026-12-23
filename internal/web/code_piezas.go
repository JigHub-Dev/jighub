package web

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"jighub/internal/stl"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func stlSize(s [3]float64) string {
	f := func(x float64) string { return strconv.FormatFloat(x, 'g', 5, 64) }
	return f(s[0]) + " × " + f(s[1]) + " × " + f(s[2])
}

// visorSTL dibuja un .stl (docs/diseno/TIPOS-DE-ARCHIVO.md). El archivo es de cualquiera: internal/stl lo acota y aquí solo
// salen números en los trazos.
func (s *Server) visorSTL(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= stl.MaxBytes
		return false
	}
	if vm.Info.Size > stl.MaxBytes {
		return vm.Fall("El archivo pesa %s: es demasiado grande para dibujarlo (el tope es %s).", vbase.HumanSize(vm.Size), vbase.HumanSize(stl.MaxBytes))
	}
	m, err := memo(s.cache, "pieza:"+s.llave(ctx, p)+":"+vm.Info.Hash, forever, func() (*stl.Mesh, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, stl.MaxBytes)
		if err != nil {
			return nil, err
		}
		return stl.Parse(data)
	})
	switch {
	case errors.Is(err, stl.ErrTooBig):
		return vm.Fall("La pieza tiene más de %s triángulos: no se dibuja.", vbase.Thousands(stl.MaxTriangles))
	case errors.Is(err, stl.ErrNotSTL):
		return vm.Fall("No se puede dibujar: %s.", err.Error())
	case err != nil:
		return vm.Fall("%s", "No se pudo leer la pieza para dibujarla.")
	}
	view := vm.V.Angle
	if !slices.Contains(stl.Views, view) {
		view = stl.Views[0]
	}
	vm.Kind, vm.BState = vbase.KindSTL, vbase.BlameNone
	vm.V.Alt = true
	vm.V.STL = &vbase.STLVM{View: view, Views: stl.Views, Drawing: m.Draw(view), Size: stlSize(m.Size), Discarded: m.Discarded}
	vm.V.Meta = vbase.PluralMiles(m.Triangles, "triángulo", "triángulos") + " · " + vbase.HumanSize(vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
