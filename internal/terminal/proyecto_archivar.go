package terminal

import "net/http"

// proyectoPlantilla pone o quita la marca de plantilla; la API contesta sin cuerpo.
func (p *peticion) proyectoPlantilla() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	metodo, queda := http.MethodPut, "queda como plantilla"
	switch p.args[1] {
	case "si":
	case "no":
		metodo, queda = http.MethodDelete, "ya no es plantilla"
	default:
		return fallo(salidaUso, "Di «si» o «no».")
	}
	return hecho(p, metodo, ruta+"/template", nil, nil, func(struct{}) { p.di("%s %s.", linea(p.args[0]), queda) })
}

func (p *peticion) proyectoArchivar() error { return p.archivo(http.MethodPut, "archivado") }

func (p *peticion) proyectoReabrir() error { return p.archivo(http.MethodDelete, "reabierto") }

func (p *peticion) archivo(metodo, queda string) error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, metodo, ruta+"/archive", nil, nil,
		func(r struct {
			Org  string `json:"org"`
			Slug string `json:"slug"`
			URL  string `json:"url"`
		}) {
			p.di("%s/%s queda %s %s", linea(r.Org), linea(r.Slug), queda, linea(r.URL))
		})
}
