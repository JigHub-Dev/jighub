package terminal

// ---- deshacer la conversión de un issue en discusión ----

import "net/http"

func ordenesDeshacerConversion() []orden {
	return []orden{
		{ruta: "issue deshacer-conversion", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueDeshacerConversion,
			ayuda: "Deshace «issue convertir»: el issue se reabre si lo cerró la conversión, y la discusión conserva sus comentarios y enlaces. Lo hace quien mantiene el proyecto."},
	}
}

func (p *peticion) issueDeshacerConversion() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/convert", nil, nil, func(x struct {
		Discussion int  `json:"discussion"`
		Reopened   bool `json:"reopened"`
	}) {
		estado := p.tr("El issue sigue como estaba antes de convertirlo.")
		if x.Reopened {
			estado = p.tr("El issue quedó abierto.")
		}
		p.di("Conversión deshecha. La discusión %d sigue con sus comentarios. %s", x.Discussion, estado)
	})
}
