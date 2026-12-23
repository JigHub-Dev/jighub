package web

// Lo que una vista de código deja copiar para seguir fuera de la web: el enlace en Markdown y la orden de jh que hace lo mismo.
// No hay «abrir en mi editor»: los esquemas que abren un editor local piden una ruta de la máquina de quien mira, y jighub no la
// sabe ni la inventa.

import (
	"strconv"
	"strings"

	"jighub/internal/terminalid"
	"jighub/internal/web/vistas/vbase"
)

// copiasDe arma lo de la carpeta o el archivo rel en l (con su @N y su tronco). base es la dirección pública de la instalación y
// proyecto, «org/nombre».
func copiasDe(base, proyecto string, l vbase.CodeLinks, rel string, carpeta bool) vbase.CopiasVM {
	perma := l.PermaFile(rel)
	if carpeta {
		perma = l.PermaTree(rel)
	}
	tx := "@" + strconv.FormatUint(l.Tx, 10)
	etiqueta := rel
	if etiqueta == "" {
		etiqueta = proyecto
	}
	if l.Trunk != "" {
		tx = l.Trunk + tx
	}
	url := strings.TrimSuffix(base, "/") + strings.NewReplacer("(", "%28", ")", "%29").Replace(perma)
	out := vbase.CopiasVM{Markdown: "[" + strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`).Replace(etiqueta+" "+tx) + "](" + url + ")"}
	if !vbase.RutaParaOrden(rel) {
		return out
	}
	fin := " --cambio @" + strconv.FormatUint(l.Tx, 10)
	if l.Trunk != "" {
		fin = " --tronco " + vbase.PalabraDeOrden(l.Trunk) + fin
	}
	jh := terminalid.Nombre + " "
	if rel != "" {
		out.Bajar = jh + "archivo bajar " + proyecto + " " + vbase.PalabraDeOrden(rel) + fin
	}
	switch {
	case !carpeta:
		out.Ver = jh + "archivo ver " + proyecto + " " + vbase.PalabraDeOrden(rel) + fin
	case rel == "":
		out.Ver = jh + "archivos " + proyecto + fin
	default:
		out.Ver = jh + "archivos " + proyecto + " --ruta " + vbase.PalabraDeOrden(rel) + fin
	}
	return out
}
