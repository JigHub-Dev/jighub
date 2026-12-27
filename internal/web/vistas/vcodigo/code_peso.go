package vcodigo

import (
	"context"

	"jighub/internal/index"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// WeightVM es la página del peso de una carpeta.
type WeightVM struct {
	vbase.Page
	L       vbase.CodeLinks
	Path    string
	W       index.Weight
	Pending bool
}

func weightHref(base, rel string) string {
	if rel == "" {
		return base + "/peso"
	}
	return base + "/peso/" + vbase.EscPath(rel)
}

// entryPath es la ruta entera de una entrada de la carpeta que se mira.
func (vm WeightVM) entryPath(name string) string {
	if vm.Path == "" {
		return name
	}
	return vm.Path + "/" + name
}

// share es el tanto por ciento de la carpeta que ocupa n.
func (vm WeightVM) share(ctx context.Context, n int64) string {
	if vm.W.Bytes <= 0 {
		return ""
	}
	pct := n * 100 / vm.W.Bytes
	if pct == 0 {
		return textos.CodigoVerMenosDe1.T(ctx)
	}
	return textos.CodigoVerPorCiento.T(ctx, pct)
}
