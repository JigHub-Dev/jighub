package terminal

import "strings"

// ---- roles propios de la organización ----

type rolPropio struct {
	Name        string   `json:"name"`
	Base        string   `json:"base"`
	Permissions []string `json:"permissions"`
}

func (p *peticion) rolesPropios() error {
	ruta, err := p.rutaEquipos() // valida la organización
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, strings.TrimSuffix(ruta, "/teams")+"/roles", q, "La organización no tiene roles propios.", func(x rolPropio) {
		p.di("%s  %s y además %s", linea(x.Name), linea(x.Base), linea(strings.Join(x.Permissions, ", ")))
	})
}
