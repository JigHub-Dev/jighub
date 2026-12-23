package terminal

import "net/http"

// El borrado programado de un proyecto: verlo y cancelarlo. Programarlo solo se hace en la web.

type borradoProgramado struct {
	Scheduled   bool   `json:"scheduled"`
	DeleteAt    string `json:"delete_at"`
	RequestedBy string `json:"requested_by"`
	Error       string `json:"error"`
}

func (p *peticion) proyectoBorrado() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta+"/deletion", nil, nil, func(r borradoProgramado) {
		if !r.Scheduled {
			p.di("%s no tiene ningún borrado programado.", linea(p.args[0]))
			return
		}
		p.di("%s se borra el %s; lo pidió @%s. Para cancelarlo: jh proyecto cancelar-borrado %s", linea(p.args[0]), linea(r.DeleteAt), linea(r.RequestedBy), linea(p.args[0]))
		if r.Error != "" {
			p.di("Último intento: %s", linea(r.Error))
		}
	})
}

func (p *peticion) proyectoCancelarBorrado() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/deletion", nil, nil, func(borradoProgramado) {
		p.di("%s ya no se borrará.", linea(p.args[0]))
	})
}
