package terminal

// Resolver y reabrir un hilo de una propuesta o de un cambio @N. Quién puede lo decide el servidor.

import "net/http"

func ordenesHilos() []orden {
	return []orden{
		{ruta: "cambio hilo resolver", args: "<org/proyecto> <@N> <hilo>", n: 3, hacer: (*peticion).cambioHiloResolver,
			ayuda: "Da por resuelto un hilo de un cambio: su identificador lo enseña «cambio comentarios». Un agente solo resuelve los que abrió él."},
		{ruta: "cambio hilo reabrir", args: "<org/proyecto> <@N> <hilo>", n: 3, hacer: (*peticion).cambioHiloReabrir, ayuda: "Vuelve a abrir un hilo resuelto. Un agente solo reabre los que abrió él."},
	}
}

func (p *peticion) hiloResuelto(donde func() (string, error), metodo, dicho string) error {
	ruta, err := donde()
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
	return p.hiloResuelto(p.propuestaRuta, http.MethodPut, "Hilo resuelto.")
}

func (p *peticion) propuestaHiloReabrir() error {
	return p.hiloResuelto(p.propuestaRuta, http.MethodDelete, "Hilo reabierto.")
}

func (p *peticion) cambioHiloResolver() error {
	return p.hiloResuelto(p.cambioRuta, http.MethodPut, "Hilo resuelto.")
}

func (p *peticion) cambioHiloReabrir() error {
	return p.hiloResuelto(p.cambioRuta, http.MethodDelete, "Hilo reabierto.")
}
