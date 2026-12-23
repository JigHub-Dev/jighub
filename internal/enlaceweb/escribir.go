package enlaceweb

import (
	"net/url"
	"strings"
)

// Direccion es la página de la web de lo que nombra e, al revés que Leer (no escribe comentarios, subpáginas ni filtros). Con ok
// falso, e no nombra una página.
func Direccion(servidor string, e Enlace) (string, bool) {
	base := strings.ToLower(strings.TrimRight(servidor, "/"))
	if e.Proyecto != "" {
		org, nombre, _ := strings.Cut(e.Proyecto, "/")
		base += "/" + url.PathEscape(org) + "/" + url.PathEscape(nombre)
	}
	q := url.Values{}
	fin := func(ruta string) (string, bool) {
		out := base + ruta
		if len(q) > 0 {
			out += "?" + q.Encode()
		}
		return out, true
	}
	uno := func(ruta, id string) (string, bool) {
		if id == "" {
			return fin(ruta)
		}
		return fin(ruta + "/" + url.PathEscape(id))
	}
	conTexto := func(ruta string) (string, bool) {
		if e.Consulta != "" {
			q.Set("q", e.Consulta)
		}
		return fin(ruta)
	}
	if e.Proyecto == "" {
		switch {
		case e.Clase == Fragmento && e.ID != "":
			return uno("/fragmentos", e.ID)
		case e.Clase == Pendientes:
			return fin("/propuestas")
		case e.Clase == Busqueda && e.Vista == EnCodigo:
			return conTexto("/buscar/codigo")
		case e.Clase == Busqueda && e.Vista == EnIssues:
			return conTexto("/issues")
		}
		return "", false
	}
	switch e.Clase {
	case Proyecto:
		return fin("")
	case Archivo, Carpeta:
		ruta := "/archivo"
		if e.Clase == Carpeta {
			ruta = "/arbol"
		}
		tronco := strings.ReplaceAll(e.Tronco, "/", "~")
		switch {
		case e.Cambio != "":
			ruta += "/" + tronco + "@" + e.Cambio
		case tronco != "":
			ruta += "/" + tronco + "@tip"
		}
		if e.Ruta != "" {
			for _, t := range strings.Split(e.Ruta, "/") {
				ruta += "/" + url.PathEscape(t)
			}
		} else if e.Clase == Archivo {
			return "", false
		}
		out, ok := fin(ruta)
		if desde, hasta, _ := strings.Cut(e.Lineas, "-"); ok && desde != "" && e.Clase == Archivo {
			out += "#L" + desde
			if hasta != "" {
				out += "-L" + hasta
			}
		}
		return out, ok
	case Cambio:
		if e.Tronco != "" {
			q.Set("tronco", e.Tronco)
		}
		return uno("/cambio", e.ID)
	case Comparacion:
		marca := func(tronco, n string) string { return strings.ReplaceAll(tronco, "/", "~") + "@" + n }
		rango := marca(e.Tronco, e.Desde) + ".."
		switch {
		case e.TroncoHasta != "":
			rango += marca(e.TroncoHasta, e.Hasta)
		case e.Tronco != "":
			rango += e.Hasta
		default:
			rango += "@" + e.Hasta
		}
		if e.Ruta != "" {
			q.Set("ruta", e.Ruta)
		}
		return fin("/comparar/" + rango)
	case Cambios:
		if e.Ruta != "" {
			ruta := "/historia"
			for _, t := range strings.Split(e.Ruta, "/") {
				ruta += "/" + url.PathEscape(t)
			}
			return fin(ruta)
		}
		return fin("/tronco")
	case Propuesta:
		return uno("/propuestas", e.ID)
	case Propuestas:
		return conTexto("/propuestas")
	case Issue:
		return uno("/issues", e.ID)
	case Issues:
		return conTexto("/issues")
	case Discusion:
		return uno("/discusiones", e.ID)
	case Discusiones:
		return conTexto("/discusiones")
	case Pagina:
		return uno("/wiki", e.ID)
	case Paginas:
		return conTexto("/wiki")
	case Ejecucion:
		return uno("/tareas/ejecuciones", e.ID)
	case Ejecuciones:
		return fin("/tareas/ejecuciones")
	case Tareas:
		return fin("/tareas")
	case Verificacion:
		return fin("/verificacion")
	case Busqueda:
		return conTexto("/buscar")
	case Version:
		return uno("/versiones", e.ID)
	case Versiones:
		return fin("/versiones")
	case Hito:
		return uno("/hitos", e.ID)
	case Hitos:
		return fin("/hitos")
	case Despliegue:
		return uno("/despliegues", e.ID)
	case Incidente:
		return uno("/incidentes", e.ID)
	case Incidentes:
		return fin("/incidentes")
	}
	return "", false
}
