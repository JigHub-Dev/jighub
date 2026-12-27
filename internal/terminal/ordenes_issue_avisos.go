package terminal

// Lo de alrededor de un issue: seguirlo o silenciarlo, y las plantillas y los tipos con los que se abre y se clasifica.

import "net/http"

func ordenesIssueAvisos() []orden {
	return []orden{
		{ruta: "issue seguir", args: "<org/proyecto> <número>", opts: "[--todo]", n: 2, marcas: []string{"todo"}, hacer: (*peticion).issueSeguir,
			ayuda: "Sigue un issue: te avisa de lo que pase en él. Con --todo, además de cada comentario."},
		{ruta: "issue silenciar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueSilenciar, ayuda: "Deja de avisarte de un issue."},
		{ruta: "issue dejar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueDejar, ayuda: "Quita que lo sigas o que lo hayas silenciado."},
		{ruta: "issue plantillas", args: "<org/proyecto>", opts: "[--plantilla ID]", n: 1, valores: []string{"plantilla"}, hacer: (*peticion).issuePlantillas,
			ayuda: "Las plantillas para abrir un issue: su identificador va en «issue abrir --plantilla». Con --plantilla ID, qué pide esa: cada campo,\nsi es obligatorio, sus opciones y la orden para abrirlo. Con --json, todo.\nSe crean en .jighub/ISSUE_TEMPLATE/ del repositorio (.md o .yml); «revisar-config» dice por qué una no se usa."},
		{ruta: "issue tipos", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).issueTipos,
			ayuda: "Los tipos de issue del proyecto, para «issue clasificar --tipo»."},
	}
}

func (p *peticion) issueSeguir() error {
	if p.marcas["todo"] {
		return p.issueSuscripcion("all", p.tr("Sigues el issue y te avisamos de cada comentario."))
	}
	return p.issueSuscripcion("subscribed", p.tr("Sigues el issue."))
}

func (p *peticion) issueSilenciar() error { return p.issueSuscripcion("muted", "Issue silenciado.") }

func (p *peticion) issueSuscripcion(estado, dicho string) error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/subscription", nil, map[string]string{"state": estado}, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) issueDejar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/subscription", nil, nil, func(struct{}) { p.di("Ya no lo sigues ni está silenciado.") })
}

func (p *peticion) issueTipos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/issue-types", q, "Este proyecto no tiene tipos de issue.", func(x struct {
		Name string `json:"name"`
	}) {
		p.di("%s", linea(x.Name))
	})
}
