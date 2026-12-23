package terminal

// La red de derivados de un proyecto. Todo lo decide /api/v1.

func ordenesDerivadosLista() []orden {
	return []orden{
		{ruta: "proyecto derivados", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoDerivados,
			ayuda: "Los derivados de un proyecto que puedes ver y cuáles están al día con él."},
	}
}

func (p *peticion) proyectoDerivados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/forks", nil, func(v struct {
		Origin    string `json:"origin"`
		Total     int    `json:"total"`
		UpToDate  int    `json:"up_to_date"`
		Truncated bool   `json:"truncated"`
		Data      []struct {
			Project string `json:"project"`
			Behind  *int   `json:"behind"`
		} `json:"data"`
	}) {
		if v.Origin != "" {
			p.di("Este proyecto es un derivado de %s.", linea(v.Origin))
		}
		if v.Total == 0 {
			p.di("No hay derivados que puedas ver.")
			return
		}
		p.di("Derivados: %d, al día %d.", v.Total, v.UpToDate)
		for _, f := range v.Data {
			switch {
			case f.Behind == nil:
				p.di("%s", linea(f.Project))
			case *f.Behind == 0:
				p.di("%s  al día", linea(f.Project))
			default:
				p.di("%s  le faltan %d cambio(s)", linea(f.Project), *f.Behind)
			}
		}
		if v.Truncated {
			p.di("Hay más: salen los %d más nuevos (el tope).", len(v.Data))
		}
	})
}
