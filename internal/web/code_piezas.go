package web

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"jighub/internal/idioma"
	"jighub/internal/stl"
	"jighub/internal/store"
	"jighub/internal/textos"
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
		return vm.Fall("%s", textos.CodigoVerPiezaGrande.T(ctx, idioma.Tamano(ctx, vm.Size), idioma.Tamano(ctx, stl.MaxBytes)))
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
		return vm.Fall("%s", textos.CodigoVerPiezaTri.T(ctx, vbase.ThousandsIn(ctx, stl.MaxTriangles)))
	case errors.Is(err, stl.ErrNotSTL):
		return vm.Fall("%s", textos.CodigoVerPiezaNoDibuja.T(ctx, idioma.Mensaje(ctx, err)))
	case err != nil:
		return vm.Fall("%s", textos.CodigoVerPiezaNoLeida.T(ctx))
	}
	view := vm.V.Angle
	if !slices.Contains(stl.Views, view) {
		view = stl.Views[0]
	}
	vm.Kind, vm.BState = vbase.KindSTL, vbase.BlameNone
	vm.V.Alt = true
	vm.V.STL = &vbase.STLVM{View: view, Views: stl.Views, Drawing: m.Draw(view), Size: stlSize(m.Size), Discarded: m.Discarded}
	vm.V.Meta = vbase.PluralIn(ctx, m.Triangles, textos.CodigoVerTriangulo, textos.CodigoVerTriangulos) + " · " + idioma.Tamano(ctx, vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
