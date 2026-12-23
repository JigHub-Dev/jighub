package terminal

import (
	"fmt"
	"net/http"
)

func ordenesCreditos() []orden {
	return []orden{
		{ruta: "proyecto creditos", args: "<org/proyecto>", n: 1, sinJSON: true, hacer: (*peticion).proyectoCreditos,
			ayuda: "El archivo de créditos en Markdown: quién contribuye desde siempre, la ayuda reconocida a mano y los avisos de seguridad\npublicados. Para guardarlo: jh proyecto creditos equipo/proyecto > CREDITOS.md"},
	}
}

func (p *peticion) proyectoCreditos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	md, err := p.api(http.MethodGet, base+"/credits", nil, nil)
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(p.out, limpiar(string(md)))
	return err
}
