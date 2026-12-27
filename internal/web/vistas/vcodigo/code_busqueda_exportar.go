package vcodigo

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// permaURL es la misma búsqueda fijada en el @N que se miró.
func (vm TextVM) permaURL() string {
	c := vm
	c.En = vbase.At(vm.Tx)
	return c.TextURL(vm.Q, 1)
}

// csvURL descarga las coincidencias de esta búsqueda.
func (vm TextVM) csvURL() string { return vm.permaURL() + "&formato=csv" }

// savedQuery es la consulta tal como se guarda para avisar: ceñida a este proyecto.
func (vm TextVM) savedQuery(ctx context.Context) string {
	q := textos.CodigoBuscaKeyProject.T(ctx) + strings.TrimPrefix(vm.Base, "/") + " " + vm.Q
	if vm.Trunk != "" {
		q += " " + textos.CodigoBuscaKeyTrunk.T(ctx) + vm.Trunk
	}
	return q
}
