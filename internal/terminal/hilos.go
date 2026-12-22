package terminal

// Resolver y reabrir un hilo de una propuesta. Quién puede lo decide el servidor.

import "net/http"

func (p *peticion) hiloResuelto(metodo, dicho string) error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	id, err := p.idArg(2)
	if err != nil {
		return err
	}
	return hecho(p, metodo, ruta+"/comments/"+id+"/resolved", nil, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) propuestaHiloResolver() error {
	return p.hiloResuelto(http.MethodPut, "Hilo resuelto.")
}

func (p *peticion) propuestaHiloReabrir() error {
	return p.hiloResuelto(http.MethodDelete, "Hilo reabierto.")
}
