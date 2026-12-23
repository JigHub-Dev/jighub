package web

// Lo que una vista de código deja copiar para seguir fuera de la web: el enlace en Markdown y la orden de jh que hace lo mismo.
// No hay «abrir en mi editor»: los esquemas que abren un editor local piden una ruta de la máquina de quien mira, y jighub no la
// sabe ni la inventa.

import (
	"strconv"
	"strings"
	"unicode"

	"jighub/internal/terminalid"
)

// CopiasVM son los textos que el menú copia; vacío, no sale.
type CopiasVM struct {
	Markdown string // [ruta@N](enlace permanente)
	Ver      string // la orden de jh que lee lo que se mira
	Bajar    string // la que lo deja en la máquina de quien la pega
}

// copiasDe arma lo de la carpeta o el archivo rel en l (con su @N y su tronco). base es la dirección pública de la instalación y
// proyecto, «org/nombre».
func copiasDe(base, proyecto string, l codeLinks, rel string, carpeta bool) CopiasVM {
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
	out := CopiasVM{Markdown: "[" + strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`).Replace(etiqueta+" "+tx) + "](" + url + ")"}
	if !rutaParaOrden(rel) {
		return out
	}
	fin := " --cambio @" + strconv.FormatUint(l.Tx, 10)
	if l.Trunk != "" {
		fin = " --tronco " + palabraDeOrden(l.Trunk) + fin
	}
	jh := terminalid.Nombre + " "
	if rel != "" {
		out.Bajar = jh + "archivo bajar " + proyecto + " " + palabraDeOrden(rel) + fin
	}
	switch {
	case !carpeta:
		out.Ver = jh + "archivo ver " + proyecto + " " + palabraDeOrden(rel) + fin
	case rel == "":
		out.Ver = jh + "archivos " + proyecto + fin
	default:
		out.Ver = jh + "archivos " + proyecto + " --ruta " + palabraDeOrden(rel) + fin
	}
	return out
}

// rutaParaOrden dice si una ruta se puede pegar en una terminal: nada de controles ni de caracteres de formato, que enseñan una
// cosa y ejecutan otra. Una que empieza por «-» se leería como opción.
func rutaParaOrden(p string) bool {
	return !strings.HasPrefix(p, "-") && !strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// palabraDeOrden es p como un solo argumento de la orden: entre comillas solo si hace falta.
func palabraDeOrden(p string) string {
	simple := p != "" && !strings.ContainsFunc(p, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/._-+@,", r))
	})
	if simple {
		return p
	}
	return shellQuote(p)
}
