package mcpsrv

import "strings"

// unread dice lo que la API no pudo leer: sin esto, lo que no sale se toma por «no hay».
func (t *text) unread(parts []string) {
	if len(parts) == 0 {
		return
	}
	t.line("No se pudo leer %s: que no salga no quiere decir que no haya. Vuelve a pedirlo antes de decidir.", t.inline(strings.Join(parts, ", "), 300))
}
