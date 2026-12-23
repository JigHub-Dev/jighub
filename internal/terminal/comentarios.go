package terminal

// Corregir un comentario propio, y poner el hito, el tipo y el estado de un issue.

import (
	"net/http"
	"strings"
)

// editarComentario cambia el texto del comentario del tercer argumento; ruta es la del issue, la propuesta o el cambio. Que sea
// tuyo lo comprueba el servidor.
func (p *peticion) editarComentario(ruta string) error {
	id, err := p.idArg(2)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta+"/comments/"+id, nil, map[string]string{"body": texto}, func(struct{}) { p.di("Comentario guardado.") })
}

func (p *peticion) issueComentarioEditar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.editarComentario(ruta)
}

func (p *peticion) propuestaComentarioEditar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.editarComentario(ruta)
}

func (p *peticion) cambioComentarioEditar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.editarComentario(ruta)
}

func (p *peticion) issueClasificar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	if v, hay := p.valores["hito"]; hay {
		in["milestone"] = strings.TrimSpace(v)
	}
	if v, hay := p.valores["tipo"]; hay {
		in["type"] = strings.TrimSpace(v)
	}
	if v, hay := p.valores["estimacion"]; hay {
		in["estimate"] = strings.TrimSpace(v)
	}
	if v, hay := p.valores["vence"]; hay {
		in["due_on"] = strings.TrimSpace(v)
	}
	if v, hay := p.valores["estado"]; hay {
		if v != "todo" && v != "doing" && v != "review" {
			return uso("--estado es todo, doing o review.")
		}
		in["status"] = v
	}
	if len(in) == 0 {
		return uso("Di qué poner: --hito, --tipo, --estimacion, --vence o --estado.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(i issue) {
		p.di("Guardado el issue #%d.", i.Number)
		p.clasificacion(i)
	})
}

// clasificacion escribe el hito, el tipo y el estado que tenga el issue.
func (p *peticion) clasificacion(i issue) {
	if i.Milestone != "" {
		p.di("Hito: %s", linea(i.Milestone))
	}
	if i.Type != "" {
		p.di("Tipo: %s", linea(i.Type))
	}
	if i.Estimate != "" {
		p.di("Estimación: %s", linea(i.Estimate))
	}
	if i.DueOn != "" {
		vencido := ""
		if i.Overdue {
			vencido = " (vencido)"
		}
		p.di("Fecha límite: %s%s", linea(i.DueOn), vencido)
	}
	if i.Status != "" {
		p.di("Estado: %s", enClaro(i.Status))
	}
}
