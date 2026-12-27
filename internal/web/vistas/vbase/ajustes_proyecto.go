package vbase

import (
	"context"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

var gruposProyecto = []ajGrupo{
	{nombre: textos.AjustesSecGeneral, paginas: []string{"general", "presentacion", "sitio"}, raras: []string{"secciones", "discusiones", "plantillas"}},
	{nombre: textos.AjustesSecQuien, paginas: []string{"acceso"}, raras: []string{"propiedades", "quien-puede"}},
	{nombre: textos.AjustesSecCambios, paginas: []string{"reglas", "congelacion", "analisis"}},
	{nombre: textos.AjustesSecAgentes, paginas: []string{"cola", "preguntas", "alertas"}, raras: []string{"copiar-enjambre"}},
	{nombre: textos.AjustesSecAutomatizar, paginas: []string{"automatizaciones", "repetidos", "webhooks"}, raras: []string{"referencias"}},
	{nombre: textos.AjustesSecPublicar, paginas: []string{"entornos", "notas"}, raras: []string{"ci", "envio"}},
	{nombre: textos.AjustesSecBorrar, paginas: []string{"espacio"}, raras: []string{"borrado"}, peligro: []string{"avanzado"}},
}

func paginasProyecto(ctx context.Context, vm ProjectSettingsVM) []ui.TabItem {
	b := vm.Ref.Base()
	todas := []ui.TabItem{
		{Key: "general", Label: textos.CuentasEntrarTabGeneral.T(ctx), Href: b + "/ajustes"},
		{Key: "acceso", Label: textos.CuentasEntrarTabAcceso.T(ctx), Href: b + "/ajustes/acceso"},
		{Key: "reglas", Label: textos.CuentasEntrarTabReglas.T(ctx), Href: b + "/ajustes/reglas"},
		{Key: "congelacion", Label: textos.CuentasEntrarTabCongelacion.T(ctx), Href: b + "/congelacion"},
		{Key: "referencias", Label: textos.CuentasEntrarTabReferencias.T(ctx), Href: b + "/ajustes/referencias"},
		{Key: "presentacion", Label: textos.CuentasEntrarTabPresentacion.T(ctx), Href: b + "/ajustes/presentacion"},
		{Key: "secciones", Label: textos.CuentasEntrarTabSecciones.T(ctx), Href: b + "/ajustes/secciones"},
		{Key: "discusiones", Label: textos.CuentasEntrarTabDiscusiones.T(ctx), Href: b + "/ajustes/discusiones"},
		{Key: "preguntas", Label: textos.CuentasEntrarTabPreguntas.T(ctx), Href: b + "/ajustes/preguntas"},
		{Key: "cola", Label: textos.CuentasEntrarTabCola.T(ctx), Href: b + "/ajustes/cola"},
		{Key: "alertas", Label: textos.CuentasEntrarTabAlertas.T(ctx), Href: b + "/ajustes/alertas"},
		{Key: "espacio", Label: textos.CuentasEntrarTabEspacio.T(ctx), Href: b + "/ajustes/espacio"},
		{Key: "avanzado", Label: textos.AjustesArchivarBorrar.T(ctx), Href: b + "/ajustes/avanzado"},
		{Key: "borrado", Label: textos.CuentasEntrarTabTextoEliminado.T(ctx), Href: b + "/ajustes/borrado"},
		{Key: "webhooks", Label: textos.CuentasEntrarTabWebhooks.T(ctx), Href: b + "/ajustes/webhooks"},
		{Key: "entornos", Label: textos.CuentasEntrarTabEntornos.T(ctx), Href: b + "/ajustes/entornos"},
		{Key: "ci", Label: textos.CuentasEntrarTabIdentidadCI.T(ctx), Href: b + "/ajustes/ci"},
		{Key: "automatizaciones", Label: textos.CuentasEntrarTabAutomatizaciones.T(ctx), Href: b + "/ajustes/automatizaciones"},
		{Key: "notas", Label: textos.CuentasEntrarTabNotas.T(ctx), Href: b + "/ajustes/notas-de-version"},
		{Key: "analisis", Label: textos.CuentasEntrarTabAnalisis.T(ctx), Href: b + "/ajustes/analisis"},
		{Key: "plantillas", Label: textos.AjustesPlantillas.T(ctx), Href: b + "/ajustes/plantillas-de-respuesta"},
	}
	// «Cola» sigue a «Preguntas»: las dos viven de Issues y con la sección apagada dan 404.
	if !vm.Ref.Project.IssuesOff {
		todas = append(todas,
			ui.TabItem{Key: "repetidos", Label: textos.AjustesRepetidos.T(ctx), Href: b + "/ajustes/issues-repetidos"},
			ui.TabItem{Key: "copiar-enjambre", Label: textos.AjustesCopiar.T(ctx), Href: b + "/ajustes/copiar-enjambre"})
	}
	if vm.CanAccess {
		todas = append(todas, ui.TabItem{Key: "quien-puede", Label: textos.AjustesQuienDescargar.T(ctx), Href: b + "/ajustes/quien-puede"})
	}
	visibles := settingsTabsFor(vm.Ref.Project, todas)
	if vm.Ref.Project.IssuesOff {
		visibles = sinClave(visibles, "cola")
	}
	return withPropertiesTab(ctx, vm, withPushTab(ctx, vm, withSiteTab(ctx, b, visibles)))
}

func sinClave(l []ui.TabItem, clave string) []ui.TabItem {
	out := l[:0]
	for _, it := range l {
		if it.Key != clave {
			out = append(out, it)
		}
	}
	return out
}

// SeccionesProyecto son las de un proyecto, con la de la página actual marcada.
func SeccionesProyecto(ctx context.Context, vm ProjectSettingsVM) []AjSeccion {
	return ordenar(ctx, gruposProyecto, paginasProyecto(ctx, vm), vm.Tab)
}

// BuscarEnProyecto busca entre los ajustes de un proyecto; solo entre lo que quien mira puede abrir.
func BuscarEnProyecto(ctx context.Context, vm ProjectSettingsVM, q string) []AjHallazgo {
	return buscarAjustes(ctx, q, SeccionesProyecto(ctx, vm), indiceProyecto, vm.CanAccess)
}
