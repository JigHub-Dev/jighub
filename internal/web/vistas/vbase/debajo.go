package vbase

import (
	"context"
	"net/url"
	"strconv"

	"jighub/internal/debajo"
	"jighub/internal/textos"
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
func underVerdictText(ctx context.Context, x debajo.Under) string {
	since := At(x.Since)
	switch x.Verdict {
	case "clear":
		return textos.ProyectoAjustesDebNada.T(ctx, since)
	case "other_lines":
		return textos.ProyectoAjustesDebOtrasLineas.T(ctx, since)
	case "near_lines":
		return textos.ProyectoAjustesDebCerca.T(ctx, since)
	case "same_lines":
		return textos.ProyectoAjustesDebMismas.T(ctx, since)
	case "unknown":
		return textos.ProyectoAjustesDebSinSaber.T(ctx, since)
	}
	return textos.ProyectoAjustesDebCambios.T(ctx, since)
}

// underLinesText marca un archivo según cuánto se acercó a las líneas miradas.
func underLinesText(ctx context.Context, lines string) string {
	switch lines {
	case debajo.LinesSame:
		return textos.ProyectoAjustesDebLineasMismas.T(ctx)
	case debajo.LinesNear:
		return textos.ProyectoAjustesDebLineasPegadas.T(ctx)
	case debajo.LinesApart:
		return textos.ProyectoAjustesDebLineasOtras.T(ctx)
	case debajo.LinesUnknown:
		return textos.ProyectoAjustesDebLineasSinVer.T(ctx)
	}
	return ""
}

func underSignalText(ctx context.Context, sig debajo.Signal) string {
	if sig.Lines > 0 {
		return textos.ProyectoAjustesDebSenalMismas.T(ctx, textos.ProyectoAjustesDebCuantos.T(ctx, sig.Lines))
	}
	return textos.ProyectoAjustesDebSenalCambio.T(ctx, sig.Changes)
}
