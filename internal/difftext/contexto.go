package difftext

import "strings"

// WithContext añade a la cabecera de cada tramo que no diga nada lo que dé label, como la función en la que cae: start es la
// primera línea del tramo en el lado nuevo y at la primera que cambia. Las líneas y sus números no se mueven.
func WithContext(diff string, label func(start, at int) string) string {
	lines := strings.Split(diff, "\n")
	changed := false
	head, start, newN, oldLeft, newLeft := -1, 0, 0, 0, 0
	for i, l := range lines {
		t := strings.TrimSuffix(l, "\r")
		if oldLeft <= 0 && newLeft <= 0 {
			if _, b, c, d, ok := header(t); ok {
				oldLeft, start, newN, newLeft, head = b, c, c, d, -1
				if strings.HasSuffix(t, "@@") {
					head = i
				}
			}
			continue
		}
		if strings.HasPrefix(t, `\`) { // «No newline at end of file»
			continue
		}
		added, removed := strings.HasPrefix(t, "+"), strings.HasPrefix(t, "-")
		if head >= 0 && (added || removed) {
			if s := label(start, newN); s != "" {
				lines[head] = strings.TrimSuffix(lines[head], "\r") + " " + s
				changed = true
			}
			head = -1
		}
		if !added {
			oldLeft--
		}
		if !removed {
			newN, newLeft = newN+1, newLeft-1
		}
	}
	if !changed {
		return diff
	}
	return strings.Join(lines, "\n")
}
