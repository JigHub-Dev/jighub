package terminal

// `jh issues-todos`: los issues de todos los proyectos que ves, o de una organización, con la búsqueda de la lista (fecha,
// vencidos, sin responsable). Lo mismo que `list_issues` sin proyecto en /mcp.

import "strings"

var ordenIssuesTodos = orden{ruta: "issues-todos", args: "[búsqueda]", opts: "[--org O] " + optPagina, n: 0, mas: 1, valores: append([]string{"org"}, paginadas...), hacer: (*peticion).issuesTodos,
	ayuda: "Los issues de todos los proyectos que ves, o de una organización con --org. Sin búsqueda, los abiertos. Vencidos: \"is:open is:vencido\";\nsin responsable: \"is:open sin:asignado\"; preguntas sin contestar: \"is:open is:pregunta sin:respuesta\"; los que llevan más sin moverse: \"is:open orden:actualizados\" o actualizado:<AAAA-MM-DD.\nPara buscar también en propuestas y comentarios, «buscar-issues»."}

func (p *peticion) issuesTodos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	consulta := ""
	if len(p.args) > 0 {
		consulta = strings.TrimSpace(p.args[0])
	}
	if org := p.valores["org"]; org != "" {
		if strings.ContainsAny(org, " /\t\r\n\":") {
			return uso("--org es el nombre corto de la organización.")
		}
		// Sin búsqueda el servidor enseña los abiertos; al añadir la organización hay que decirlo.
		if consulta == "" {
			consulta = "is:open"
		}
		consulta += " org:" + org
	}
	if consulta != "" {
		q.Set("q", consulta)
	}
	return lista(p, "/api/v1/issues", q, "No hay issues que cumplan eso.", func(x struct {
		issueFila
		Org     string `json:"org"`
		Project string `json:"project"`
	}) {
		campos := p.camposDeFila(x.issueFila)
		campos[0] = linea(x.Org) + "/" + linea(x.Project) + campos[0]
		p.di("%s", partes(campos...))
	})
}
