package terminal

// Lo que dejaron las importaciones que no terminaron: /api/v1/instance/import-leftovers. Solo para quien administra.

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaImportacionesSinTerminar = "/api/v1/instance/import-leftovers"

var ordenImportacionesInstalacion = orden{ruta: "instalacion importaciones", hacer: (*peticion).instalacionImportaciones,
	ayuda: "Lo que dejaron en jig las importaciones que no terminaron.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenImportacionOlvidar = orden{ruta: "instalacion importaciones olvidar", args: "<id>", n: 1, hacer: (*peticion).instalacionImportacionOlvidar,
	ayuda: "Quita el apunte, que deja de contar en la cuota; en jig no se borra nada.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

func (p *peticion) instalacionImportaciones() error {
	return hecho(p, http.MethodGet, rutaImportacionesSinTerminar, nil, nil, func(x struct {
		Leftovers []struct {
			ID         string `json:"id"`
			JigProject string `json:"jig_project"`
			Requested  string `json:"requested_at"`
			Why        string `json:"why"`
		} `json:"leftovers"`
	}) {
		if len(x.Leftovers) == 0 {
			p.di("No hay importaciones sin terminar.")
			return
		}
		for _, l := range x.Leftovers {
			p.di("%s %s (pedida %s) %s", linea(l.ID), linea(l.JigProject), linea(l.Requested), linea(l.Why))
		}
	})
}

func (p *peticion) instalacionImportacionOlvidar() error {
	id := p.args[0]
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return uso("El apunte se da con su identificador, como sale en «jh instalacion importaciones».")
	}
	return hecho(p, http.MethodDelete, rutaImportacionesSinTerminar+"/"+url.PathEscape(id), nil, nil, func(x struct {
		JigProject string `json:"jig_project"`
	}) {
		p.di("Apunte quitado. En jig no se ha borrado nada; si «%s» sigue allí y sobra, bórralo.", linea(x.JigProject))
	})
}
