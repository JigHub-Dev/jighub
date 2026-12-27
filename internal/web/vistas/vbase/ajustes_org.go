package vbase

import (
	"context"
	"slices"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

var gruposOrg = []ajGrupo{
	{nombre: textos.AjustesSecGeneral, paginas: []string{"proyectos", "paquetes", "presentacion"}, raras: []string{"proyectos-nuevos", "tipos", "propiedades", "moderacion"}},
	{nombre: textos.AjustesSecQuien, paginas: []string{"miembros", "equipos", "externos", "accesos", "visibilidad"}, raras: []string{"roles", "cargos"}},
	{nombre: textos.AjustesSecCambios, paginas: []string{"reglas", "congelacion"}},
	{nombre: textos.AjustesSecAgentes, paginas: []string{"agentes"}, raras: []string{"identidad-ci"}},
	{nombre: textos.AjustesSecAutomatizar, paginas: []string{"webhooks", "aplicaciones"}, raras: []string{"referencias"}},
	{nombre: textos.AjustesSecSeguridad, paginas: []string{"seguridad", "auditoria"}, raras: []string{"redes"}},
	{nombre: textos.AjustesSecPlanBorrado, paginas: []string{"facturacion", "patrocinio"}, raras: []string{"margen"}, peligro: []string{"nombre", "borrar"}},
}

// paginasOrg son las que quien mira puede abrir. A un miembro le quedan cinco.
func paginasOrg(ctx context.Context, vm OrgVM) []ui.TabItem {
	base := "/orgs/" + vm.Org.Slug
	t := []ui.TabItem{
		{Key: "proyectos", Label: textos.ComunProyectos.T(ctx), Href: base + "/proyectos"},
		{Key: "miembros", Label: textos.CuentasEntrarTabMiembros.T(ctx), Href: base + "/miembros"},
		{Key: "equipos", Label: textos.CuentasEntrarTabEquipos.T(ctx), Href: base + "/equipos"},
		{Key: "agentes", Label: textos.ComunAgentes.T(ctx), Href: base + "/agentes"},
		{Key: "paquetes", Label: textos.CuentasEntrarTabPaquetes.T(ctx), Href: base + "/paquetes"},
	}
	if vm.CanManage || vm.HasDuty {
		t = append(t, ui.TabItem{Key: "cargos", Label: textos.CuentasEntrarTabCargos.T(ctx), Href: base + "/cargos"})
	}
	if vm.CanBilling {
		t = append(t, ui.TabItem{Key: "facturacion", Label: textos.CuentasEntrarTabFacturacion.T(ctx), Href: base + "/facturacion"})
	}
	if !vm.CanManage {
		return t
	}
	return slices.Concat(t, []ui.TabItem{
		{Key: "presentacion", Label: textos.CuentasEntrarTabPresentacion.T(ctx), Href: base + "/presentacion"},
		{Key: "externos", Label: textos.CuentasEntrarTabExternos.T(ctx), Href: base + "/externos"},
		{Key: "accesos", Label: textos.CuentasEntrarTabQuienPuede.T(ctx), Href: base + "/accesos"},
		{Key: "visibilidad", Label: textos.CuentasEntrarVisibilidad.T(ctx), Href: base + "/visibilidad"},
		{Key: "tipos", Label: textos.CuentasEntrarTabTipos.T(ctx), Href: base + "/tipos-de-issue"},
		{Key: "propiedades", Label: textos.CuentasEntrarTabPropiedades.T(ctx), Href: base + "/propiedades"},
		{Key: "roles", Label: textos.CuentasEntrarTabRoles.T(ctx), Href: base + "/roles"},
		{Key: "referencias", Label: textos.CuentasEntrarTabReferencias.T(ctx), Href: base + "/referencias"},
		{Key: "webhooks", Label: textos.CuentasEntrarTabWebhooks.T(ctx), Href: base + "/webhooks"},
		{Key: "aplicaciones", Label: textos.CuentasEntrarTabAplicaciones.T(ctx), Href: base + "/aplicaciones"},
		{Key: "patrocinio", Label: textos.CuentasEntrarTabPatrocinio.T(ctx), Href: base + "/patrocinio"},
		{Key: "moderacion", Label: textos.CuentasEntrarTabModeracion.T(ctx), Href: base + "/moderacion"},
		{Key: "auditoria", Label: textos.CuentasEntrarTabAuditoria.T(ctx), Href: base + "/auditoria"},
		{Key: "reglas", Label: textos.CuentasEntrarTabReglas.T(ctx), Href: base + "/reglas"},
		{Key: "congelacion", Label: textos.CuentasEntrarTabCongelacion.T(ctx), Href: base + "/congelacion"},
		{Key: "identidad-ci", Label: textos.CuentasEntrarTabIdentidadCI.T(ctx), Href: base + "/identidad-ci"},
		{Key: "proyectos-nuevos", Label: textos.CuentasEntrarTabProyectosNuevos.T(ctx), Href: base + "/proyectos-nuevos"},
		{Key: "redes", Label: textos.CuentasEntrarTabRedes.T(ctx), Href: base + "/redes"},
		{Key: "seguridad", Label: textos.CuentasEntrarSeguridad.T(ctx), Href: base + "/seguridad"},
		{Key: "margen", Label: textos.OrgDGraceTitle.T(ctx), Href: base + "/margen-de-borrado"},
		{Key: "nombre", Label: textos.ComunNombre.T(ctx), Href: base + "/nombre"},
		{Key: "borrar", Label: textos.CuentasEmpresaBorrar.T(ctx), Href: base + "/borrar"},
	})
}

// SeccionesOrg son las de una organización, con la de la página actual marcada.
func SeccionesOrg(ctx context.Context, vm OrgVM) []AjSeccion {
	s := ordenar(ctx, gruposOrg, paginasOrg(ctx, vm), vm.Tab)
	// Sin nada que borrar a la vista, la última sección es solo «Plan».
	if n := len(s); n > 0 && !vm.CanManage && s[n-1].Nombre == textos.AjustesSecPlanBorrado.T(ctx) {
		s[n-1].Nombre = textos.AjustesSecPlan.T(ctx)
	}
	return s
}

// BuscarEnOrg busca entre los ajustes de una organización; solo entre lo que quien mira puede abrir.
func BuscarEnOrg(ctx context.Context, vm OrgVM, q string) []AjHallazgo {
	entradas := indiceOrg
	if vm.CanTeams {
		entradas = slices.Concat(indiceOrg, indiceOrgEquipos)
	}
	return buscarAjustes(ctx, q, SeccionesOrg(ctx, vm), entradas, vm.CanManage)
}
