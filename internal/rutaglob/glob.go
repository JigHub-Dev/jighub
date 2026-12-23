// Package rutaglob compara rutas del proyecto con patrones como los de jig (F2 §A.4.2) y .gitattributes: `*` y `?` dentro de
// un tramo y `**` como tramo entero, cero o más carpetas. Sin clases ni llaves. Distingue mayúsculas.
package rutaglob

// Match compara tramo a tramo (patrón y ruta ya partidos por «/»). Con un solo punto de vuelta por `**` cuesta como mucho
// tramos × tramos.
func Match(pattern, path []string) bool {
	i, j, star, from := 0, 0, -1, 0
	for j < len(path) {
		switch {
		case i < len(pattern) && pattern[i] == "**":
			star, from = i, j
			i++
		case i < len(pattern) && Name(pattern[i], path[j]):
			i, j = i+1, j+1
		case star >= 0:
			from++
			i, j = star+1, from
		default:
			return false
		}
	}
	for i < len(pattern) && pattern[i] == "**" {
		i++
	}
	return i == len(pattern)
}

// Name compara un tramo: `*` es cualquier cosa y `?` un carácter.
func Name(pattern, name string) bool {
	p, n := []rune(pattern), []rune(name)
	i, j, star, from := 0, 0, -1, 0
	for j < len(n) {
		switch {
		case i < len(p) && p[i] == '*':
			star, from = i, j
			i++
		case i < len(p) && (p[i] == '?' || p[i] == n[j]):
			i, j = i+1, j+1
		case star >= 0:
			from++
			i, j = star+1, from
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}
