package terminal

// Los cargos de una organización: GET /api/v1/orgs/{org}/duties.

var ordenOrgCargos = orden{ruta: "organizacion cargos", args: "<organización>", n: 1, hacer: (*peticion).organizacionCargos,
	ayuda: "Quién lleva la seguridad o la facturación sin ser dueño. Se dan y se quitan en la web, por un dueño."}

func (p *peticion) organizacionCargos() error {
	ruta, err := p.rutaOrg("/duties")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(rows []struct {
		Duty   string `json:"duty"`
		Handle string `json:"handle"`
		Name   string `json:"display_name"`
	}) {
		if len(rows) == 0 {
			p.di("Nadie tiene cargo: lo hacen los dueños.")
		}
		for _, x := range rows {
			p.di("%s", partes(linea(x.Duty), "@"+linea(x.Handle), linea(x.Name)))
		}
	})
}
