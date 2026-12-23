package terminal

// `jh version publicar --ensayo`: la lista de antes de publicar, sin publicar nada.

func (p *peticion) versionAntes(ruta string) error {
	type lista struct {
		Checks []struct {
			State string `json:"state"`
			Text  string `json:"text"`
		} `json:"checks"`
	}
	return leer(p, ruta+"/readiness", nil, func(l lista) {
		if len(l.Checks) == 0 {
			p.di("Sin nada que avisar.")
		}
		for _, c := range l.Checks {
			mark := "ok   "
			switch c.State {
			case "warn":
				mark = "ojo  "
			case "info":
				mark = "-    "
			}
			p.di("%s%s", mark, linea(c.Text))
		}
	})
}
