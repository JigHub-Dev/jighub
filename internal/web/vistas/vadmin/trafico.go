package vadmin

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/trafico"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"slices"
	"strings"
)

// TrafficVM es el dato de la pantalla «Tráfico».
type TrafficVM struct {
	vbase.Page
	trafico.Report
	Off bool
}

// Newest son los días del más reciente al más antiguo.
func (vm TrafficVM) Newest() []trafico.Day {
	out := slices.Clone(vm.Days)
	slices.Reverse(out)
	return out
}

// pageHref es el enlace a una página anotada (una ruta dentro del proyecto).
func (vm TrafficVM) pageHref(name string) string {
	return (&url.URL{Path: vm.Proj.Base() + strings.TrimSuffix(name, "/")}).EscapedPath()
}

func pageLabel(ctx context.Context, name string) string {
	if name == "/" {
		return textos.OrgHTraficoPortada.T(ctx)
	}
	return name
}
