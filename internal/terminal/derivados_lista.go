package terminal

// La red de derivados de un proyecto. Todo lo decide /api/v1.

func ordenesDerivadosLista() []orden {
	return []orden{
		{ruta: "proyecto derivados", args: "<org/proyecto>", opts: "[--cursor C]", n: 1, valores: []string{"cursor"}, hacer: (*peticion).proyectoDerivados,
			ayuda: "Los derivados de un proyecto que puedes ver y cuáles están al día con él."},
	}
}

func (p *peticion) proyectoDerivados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, base+"/forks", q, func(v struct {
		Origin    string `json:"origin"`
		Total     int    `json:"total"`
		UpToDate  int    `json:"up_to_date"`
		Truncated bool   `json:"truncated"`
		Next      string `json:"next_cursor"`
		Data      []struct {
			Project string `json:"project"`
			Behind  *int   `json:"behind"`
		} `json:"data"`
	}) {
		if v.Origin != "" {
			p.di("Este proyecto es un derivado de %s.", linea(v.Origin))
		}
		otra := v.Next != "" || p.valores["cursor"] != ""
		if v.Total == 0 && !otra {
			p.di("No hay derivados que puedas ver.")
			return
		}
		if otra {
			p.di("Derivados en esta página: %d, al día %d.", v.Total, v.UpToDate)
		} else {
			p.di("Derivados: %d, al día %d.", v.Total, v.UpToDate)
		}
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
		switch {
		case v.Next != "":
			p.di("Hay más: --cursor %s", linea(v.Next))
		case v.Truncated:
			p.di("Hay más: salen los %d más nuevos (el tope).", len(v.Data))
		}
	})
}
