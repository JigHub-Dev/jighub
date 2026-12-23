package terminal

// Los primeros pasos de la cuenta: la lista de «Primeros pasos» de la web, en la terminal.

func ordenesBienvenida() []orden {
	return []orden{
		{ruta: "primeros-pasos", hacer: (*peticion).primerosPasos,
			ayuda: "Lo que te falta para empezar (passkey, proyecto, agente, token), marcado según lo que ya hiciste. Es de la cuenta de una persona."},
	}
}

func (p *peticion) primerosPasos() error {
	return leer(p, "/api/v1/user/first-steps", nil, func(x struct {
		Done  int `json:"done"`
		Total int `json:"total"`
		Steps []struct {
			Title string `json:"title"`
			Done  bool   `json:"done"`
			URL   string `json:"url"`
		} `json:"steps"`
	}) {
		p.di("%d de %d hechos.", x.Done, x.Total)
		for _, s := range x.Steps {
			if s.Done {
				p.di("[x] %s", linea(s.Title))
				continue
			}
			p.di("[ ] %s  %s", linea(s.Title), linea(s.URL))
		}
	})
}
