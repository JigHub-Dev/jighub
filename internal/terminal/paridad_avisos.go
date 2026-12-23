package terminal

// Volver a como estaba con los avisos de una propuesta o una discusión (la de un issue es «issue dejar»).

import "net/http"

func ordenesDejarDeSeguir() []orden {
	return []orden{
		{ruta: "propuesta dejar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaDejar,
			ayuda: "Quita que sigas una propuesta o que la hayas silenciado."},
		{ruta: "discusion dejar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionDejar,
			ayuda: "Quita que sigas una discusión o que la hayas silenciado."},
	}
}

func (p *peticion) propuestaDejar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.dejarAvisos(ruta)
}

func (p *peticion) discusionDejar() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	return p.dejarAvisos(ruta)
}

func (p *peticion) dejarAvisos(ruta string) error {
	return hecho(p, http.MethodDelete, ruta+"/subscription", nil, nil, func(struct{}) { p.di("Ya no la sigues ni está silenciada.") })
}
