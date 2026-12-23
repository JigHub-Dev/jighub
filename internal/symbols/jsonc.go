package symbols

import "strings"

// JSONC quita los comentarios y las comas sobrantes de un JSON «con comentarios», como el de un tsconfig.
func JSONC(src string) []byte {
	out := make([]byte, 0, len(src))
	comma := -1 // dónde quedó una coma que sobra si lo siguiente cierra
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(src) && src[j] != '"' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(src))
			out, comma, i = append(out, src[i:j]...), -1, j-1
		case strings.HasPrefix(src[i:], "//"):
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 3
			out = append(out, ' ')
		case c == ',':
			comma = len(out)
			out = append(out, c)
		default:
			if (c == '}' || c == ']') && comma >= 0 {
				out[comma] = ' '
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				comma = -1
			}
			out = append(out, c)
		}
	}
	return out
}
