package terminal

import "strings"

// loNoLeido dice lo que el servidor no pudo leer: sin esto, lo que no sale se toma por «no hay».
func (p *peticion) loNoLeido(partes []string) {
	if len(partes) > 0 {
		p.di("No se pudo leer %s: puede faltar algo.", linea(strings.Join(partes, ", ")))
	}
}
