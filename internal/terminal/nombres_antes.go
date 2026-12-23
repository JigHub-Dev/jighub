package terminal

// `jh archivo nombres`: cómo se llamaba antes un archivo.

import (
	"net/url"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesNombresAntes() []orden {
	return []orden{
		{ruta: "archivo nombres", args: "<org/proyecto> <ruta>", opts: "[--cambio @N]", n: 2, valores: []string{"cambio"}, hacer: (*peticion).archivoNombres,
			ayuda: "Cómo se llamaba antes un archivo de principal y hasta qué @N."},
	}
}

func (p *peticion) archivoNombres() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": {strings.TrimPrefix(p.args[1], "/")}}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/former-names", q, func(x struct {
		Names []struct {
			Tx   uint64 `json:"tx"`
			From string `json:"from"`
		} `json:"names"`
		Truncated bool `json:"truncated"`
	}) {
		if len(x.Names) == 0 {
			p.di("No consta que se llamara de otra forma.")
		}
		for _, n := range x.Names {
			p.di("%s", partes("hasta @"+n10(n.Tx-1), linea(n.From)))
		}
		if x.Truncated && len(x.Names) > 0 {
			ultimo := x.Names[len(x.Names)-1]
			p.di("Puede haber más: se siguen %d renombres de una vez. Los anteriores: %s archivo nombres %s %s --cambio @%s", len(x.Names), terminalid.Nombre, linea(p.args[0]), linea(ultimo.From), n10(ultimo.Tx-1))
		}
	})
}
