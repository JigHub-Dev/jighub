package vbase

import (
	"jighub/internal/debajo"
	"net/url"
	"strconv"
)

// UnderVM es la página de lo que cambió debajo.
type UnderVM struct {
	Page
	L     CodeLinks
	Since string // lo escrito en «desde»
	Paths string // una ruta por línea
	// Prop: la pregunta sale de esa propuesta (0: de lo escrito).
	Prop      int
	PropHref  string
	PropTitle string
	Under     *debajo.Under
	Why       string // por qué no se pudo mirar
	Pending   bool
}

func UnderHref(base string, since uint64, paths ...string) string {
	q := url.Values{}
	if since > 0 {
		q.Set("desde", strconv.FormatUint(since, 10))
	}
	for _, p := range paths {
		if p != "" {
			q.Add("ruta", p)
		}
	}
	if len(q) == 0 {
		return base + "/debajo"
	}
	return base + "/debajo?" + q.Encode()
}

// underDir es la ruta tal como se escribe en la página: una carpeta, con «/».
func UnderDir(rel string, dir bool) string {
	if rel != "" && dir {
		return rel + "/"
	}
	return rel
}

// underTrigger: en la propuesta se pide al cargar; en la cola, al ver la fila.
func underTrigger(short bool) string {
	if short {
		return "revealed"
	}
	return "load"
}

// underSlotURL es el trozo con la señal de la propuesta n.
func underSlotURL(base string, n int, short bool) string {
	u := base + "/propuestas/" + strconv.Itoa(n) + "/debajo"
	if short {
		u += "?corto=1"
	}
	return u
}

// underVerdictText dice en una frase lo que entró.
func underVerdictText(x debajo.Under) string {
	since := At(x.Since)
	switch x.Verdict {
	case "clear":
		return "No entró nada en lo que miras desde " + since + "."
	case "other_lines":
		return "Entraron cambios en esos archivos desde " + since + ", en otras líneas."
	case "near_lines":
		return "Entraron cambios pegados a esas líneas desde " + since + ": al unir suele chocar."
	case "same_lines":
		return "Entraron cambios en las mismas líneas desde " + since + "."
	case "unknown":
		return "No se pudo mirar todo lo que entró desde " + since + ": puede haber cambios en las mismas líneas."
	}
	return "Entraron cambios en lo que miras desde " + since + "."
}

// underLinesText marca un archivo según cuánto se acercó a las líneas miradas.
func underLinesText(lines string) string {
	switch lines {
	case debajo.LinesSame:
		return "mismas líneas"
	case debajo.LinesNear:
		return "líneas pegadas"
	case debajo.LinesApart:
		return "otras líneas"
	case debajo.LinesUnknown:
		return "líneas sin comprobar"
	}
	return ""
}

func underSignalText(sig debajo.Signal) string {
	if sig.Lines > 0 {
		return "Hay cambios debajo en las mismas líneas (" + Plural(sig.Lines, "cambio", "cambios") + ")"
	}
	return "Cambió debajo desde que se propuso (" + Plural(sig.Changes, "cambio", "cambios") + " en sus archivos)"
}
