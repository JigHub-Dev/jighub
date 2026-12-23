package md

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Los enlaces que un texto hace a líneas de un archivo concreto: es como se sabe, desde el archivo, qué conversaciones hablan de
// él (internal/enlaceslineas). A diferencia de PinLineLinks y de las citas, aquí vale cualquier forma de escribir el enlace
// (suelto, entre ángulos, `[palabras](url)` o sin el dominio): habla de esas líneas igual.

// maxLinksPerText es cuántos enlaces a un mismo archivo se cuentan de un texto.
const maxLinksPerText = 20

// LineSpan es un enlace a las líneas From..To (desde 1, incluidas) de un archivo. Tx es el @N escrito en el enlace; 0 si va a
// la punta o a un marcador, que no se sabe a qué cambio apuntaba.
type LineSpan struct {
	Tx       uint64
	From, To int
}

// LinksToLines devuelve los enlaces de src a líneas de path (sin escapar) en org/project y el tronco trunk ("" es principal).
func LinksToLines(src, org, project, trunk, path string) []LineSpan {
	base := "/" + org + "/" + project + "/archivo/"
	if path == "" || len(src) < len(base) {
		return nil
	}
	re, err := regexp.Compile(`(?i:` + regexp.QuoteMeta(base) + `)` + "([^\\s<>\"'#?`]+)" + `#L([1-9]\d{0,6})(?:-L?([1-9]\d{0,6}))?`)
	if err != nil {
		return nil
	}
	host := ""
	if o := origin.Load(); o != nil {
		host = *o
	}
	var out []LineSpan
	seen := map[LineSpan]bool{}
	for _, m := range re.FindAllStringSubmatchIndex(src, -1) {
		if !linkFrom(src, m[0], host) {
			continue
		}
		tx, linkTrunk, linkPath, ok := splitLineRef(src[m[2]:m[3]])
		if !ok || linkTrunk != trunk || linkPath != path {
			continue
		}
		span := LineSpan{Tx: tx}
		span.From, _ = strconv.Atoi(src[m[4]:m[5]])
		span.To = span.From
		if m[6] >= 0 {
			span.To, _ = strconv.Atoi(src[m[6]:m[7]])
		}
		if span.To < span.From {
			span.From, span.To = span.To, span.From
		}
		if seen[span] {
			continue
		}
		seen[span] = true
		if out = append(out, span); len(out) == maxLinksPerText {
			break
		}
	}
	return out
}

// linkFrom dice si la ruta que empieza en src[i] es de este jighub: va sin dominio o detrás del suyo. La de otro sitio con la
// misma forma no cuenta.
func linkFrom(src string, i int, host string) bool {
	if i == 0 || strings.IndexByte(" \t\r\n(<[*_~|>:", src[i-1]) >= 0 {
		return true
	}
	return host != "" && i >= len(host) && strings.EqualFold(src[i-len(host):i], host)
}

// splitLineRef lee lo que va entre `/archivo/` y `#`: `@N/ruta`, `tronco@N/ruta`, `@marcador/ruta` o `ruta`.
func splitLineRef(rest string) (tx uint64, trunk, path string, ok bool) {
	first, after, more := strings.Cut(rest, "/")
	plain, err := url.PathUnescape(first)
	if err != nil {
		return 0, "", "", false
	}
	switch ref := lineLinkRef.FindStringSubmatch(plain); {
	case strings.HasPrefix(plain, "@"):
		if !more {
			return 0, "", "", false
		}
		tx, _ = strconv.ParseUint(plain[1:], 10, 64) // un marcador (`@verde`) queda en 0
		path = after
	case ref != nil:
		if !more {
			return 0, "", "", false
		}
		if trunk = strings.ReplaceAll(ref[1], "~", "/"); trunk == "principal" {
			trunk = ""
		}
		tx, _ = strconv.ParseUint(ref[2], 10, 64) // `tip` queda en 0
		path = after
	default:
		path = rest
	}
	if path, err = url.PathUnescape(path); err != nil || path == "" {
		return 0, "", "", false
	}
	return tx, trunk, path, true
}
