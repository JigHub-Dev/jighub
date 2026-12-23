package difftext

import "strings"

// Added son los tramos de líneas nuevas de un diff unificado, como pares [desde, hasta, desde, hasta...] numerados en el
// archivo de después. Un diff vacío no da ninguno.
func Added(diff string) []int32 {
	var out []int32
	var newN, oldLeft, newLeft int
	for _, l := range strings.Split(diff, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if oldLeft <= 0 && newLeft <= 0 {
			if _, b, c, d, ok := header(l); ok {
				oldLeft, newN, newLeft = b, c, d
			}
			continue
		}
		switch {
		case strings.HasPrefix(l, `\`): // «No newline at end of file»
		case strings.HasPrefix(l, "+"):
			if n := len(out); n > 0 && int(out[n-1]) == newN-1 {
				out[n-1] = int32(newN)
			} else {
				out = append(out, int32(newN), int32(newN))
			}
			newN, newLeft = newN+1, newLeft-1
		case strings.HasPrefix(l, "-"):
			oldLeft--
		default:
			newN, oldLeft, newLeft = newN+1, oldLeft-1, newLeft-1
		}
	}
	return out
}
