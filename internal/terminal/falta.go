package terminal

// propuestaFalta enseña lo que le falta a una propuesta para unirse.
func (p *peticion) propuestaFalta() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/missing", nil, func(x struct {
		Number  int    `json:"number"`
		Version int    `json:"version"`
		State   string `json:"state"`
		Ready   bool   `json:"ready"`
		Items   []struct {
			State    string `json:"state"`
			Title    string `json:"title"`
			Detail   string `json:"detail"`
			Who      string `json:"who"`
			Action   string `json:"action"`
			Optional bool   `json:"optional"`
		} `json:"items"`
	}) {
		listo := "no puedes unirla todavía"
		if x.Ready {
			listo = "puedes unirla"
		}
		p.di("Propuesta #%d, versión %d: %s.", x.Number, x.Version, listo)
		for _, n := range x.Items {
			estado := map[string]string{"done": "cumplido", "missing": "falta", "blocked": "bloquea"}[n.State]
			if n.Optional {
				estado += " (no impide unir)"
			}
			p.di("%s", partes(estado, linea(n.Title)))
			if n.State == "done" {
				continue
			}
			if n.Detail != "" {
				p.di("  %s", linea(n.Detail))
			}
			if n.Who != "" {
				p.di("  quién: %s", linea(n.Who))
			}
			if n.Action != "" {
				p.di("  qué hacer: %s", linea(n.Action))
			}
		}
	})
}
