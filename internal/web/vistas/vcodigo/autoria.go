package vcodigo

import (
	"context"
	"jighub/internal/autoria"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// mismoNombre dice si el nombre que declara jig ya es el de la cuenta, para no escribirlo dos veces.
func mismoNombre(agent string, c vbase.CuentaFirma) bool { return strings.EqualFold(agent, c.Handle) }

// AutoriaVM es la pantalla Ajustes → Autoría.
type AutoriaVM struct {
	vbase.Page
	autoria.Panel
	// Marcar es la lista que llega con todo marcado («sueltos» o «vinculados») y MarcarOrg su organización: «Marcar todos» es
	// un enlace que vuelve a pedir la pantalla, sin JavaScript.
	Marcar, MarcarOrg string
}

func (vm AutoriaVM) marcada(lista, org string) bool { return vm.Marcar == lista && vm.MarcarOrg == org }

// marcarHref es la pantalla con la lista de esa organización marcada o, si ya lo está, sin marcas.
func (vm AutoriaVM) marcarHref(lista, org string) string {
	ancla := "#" + lista + "-" + org
	if vm.marcada(lista, org) {
		return AutoriaPath + ancla
	}
	return AutoriaPath + "?marcar=" + lista + "&org=" + org + ancla
}

// proyectosDe nombra hasta tres proyectos y dice cuántos más hay.
func proyectosDe(ctx context.Context, slugs []string) string {
	if len(slugs) <= 3 {
		return strings.Join(slugs, ", ")
	}
	return textos.RevisionAgentesAutoriaYMas.T(ctx, strings.Join(slugs[:3], ", "), len(slugs)-3)
}

const AutoriaPath = "/ajustes/autoria"
