package terminal

// Cómo citar un proyecto (CITATION.cff). Todo lo decide /api/v1.

import "strings"

func ordenesCita() []orden {
	return []orden{
		{ruta: "proyecto citar", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoCitar,
			ayuda: "La cita en texto y BibTeX de un proyecto con CITATION.cff en la raíz."},
	}
}

func (p *peticion) proyectoCitar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/citation", nil, func(v struct {
		Path   string `json:"path"`
		Text   string `json:"text"`
		BibTeX string `json:"bibtex"`
	}) {
		p.di("%s", linea(v.Text))
		p.di("\n%s", strings.TrimRight(bloque(v.BibTeX), "\n"))
	})
}
