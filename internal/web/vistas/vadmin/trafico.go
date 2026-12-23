package vadmin

import (
	"jighub/internal/trafico"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"slices"
	"strconv"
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

func pageLabel(name string) string {
	if name == "/" {
		return "/ (portada)"
	}
	return name
}

func trafficNumber(n int64) string { return strconv.FormatInt(n, 10) }
