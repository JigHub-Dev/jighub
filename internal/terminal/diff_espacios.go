package terminal

// --sin-espacios y --contexto: pedir un diff recortado para leerlo (lo recorta el servidor) y decir qué faltó.

import (
	"fmt"
	"net/url"
	"strconv"
)

const optRecorte = " [--sin-espacios] [--contexto N]"

// recorte pone en q lo que piden --sin-espacios y --contexto; pedido dice si venía alguno.
func (p *peticion) recorte(q url.Values) (pedido bool, err error) {
	if p.marcas["sin-espacios"] {
		q.Set("ignore_space", "true")
		pedido = true
	}
	if v, hay := p.valores["contexto"]; hay {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 3 {
			return false, uso("--contexto va de 0 a 3 líneas sin cambios a cada lado.")
		}
		q.Set("context", strconv.Itoa(n))
		pedido = true
	}
	return pedido, nil
}

// notaEspacios es lo que se dice de un diff del que se quitó lo que solo eran espacios; vacío si no se quitó nada.
func (p *peticion) notaEspacios(ocultas int, solo bool) string {
	switch {
	case solo:
		return p.tr("Solo cambió en espacios: sin diff.")
	case ocultas > 0:
		return fmt.Sprintf(p.tr("Líneas que solo cambiaban espacios, ocultas: %d."), ocultas)
	}
	return ""
}
