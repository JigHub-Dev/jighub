package terminal

// `jh por-revisar quitarme`: quitarse de una revisión pedida que no le toca.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (p *peticion) porRevisarQuitarme() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	que, cambio := strings.CutPrefix(p.args[1], "@")
	que = strings.TrimPrefix(que, "#")
	n, err := strconv.ParseUint(que, 10, 63)
	if err != nil || n == 0 {
		return fallo(salidaUso, "Di qué: el número de la propuesta (12) o el cambio (@40).")
	}
	q := url.Values{}
	if cambio {
		q.Set("change", que)
	} else {
		q.Set("proposal", que)
	}
	return hecho(p, http.MethodDelete, base+"/review-queue", q, nil, func(struct{}) { p.di("Ya no se te pide esa revisión.") })
}
