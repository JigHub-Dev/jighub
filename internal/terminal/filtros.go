package terminal

import "net/http"

// Filtros de issues guardados de un proyecto y su aviso.

func ordenesFiltros() []orden {
	return []orden{
		{ruta: "issue filtros", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).filtros,
			ayuda: "Los filtros de issues guardados que ves: los tuyos y los compartidos. Para ver los issues que cumplen uno ahora:\n«issues <org/proyecto> --buscar» con su búsqueda."},
		{ruta: "issue filtro crear", args: "<org/proyecto>", opts: "--nombre N --buscar Q [--compartido] [--fijado]", n: 1,
			valores: []string{"nombre", "buscar"}, marcas: []string{"compartido", "fijado"}, hacer: (*peticion).filtroCrear,
			ayuda: "Guarda un filtro de issues. Compartirlo pide permiso para unir en el proyecto."},
		{ruta: "issue filtro editar", args: "<org/proyecto> <id>", opts: "[--nombre N] [--buscar Q] [--fijado si|no]", n: 2,
			valores: []string{"nombre", "buscar", "fijado"}, hacer: (*peticion).filtroEditar,
			ayuda: "Cambia el nombre, la búsqueda o si está fijado; lo que no digas se queda."},
		{ruta: "issue filtro borrar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).filtroBorrar, ayuda: "Borra un filtro guardado."},
		{ruta: "issue filtro aviso", args: "<org/proyecto> <id> <si|no>", n: 3, hacer: (*peticion).filtroAviso,
			ayuda: "Enciende o apaga tu aviso de issues nuevos que entran en el filtro."},
	}
}

type filtroIssues struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Query  string `json:"query"`
	Shared bool   `json:"shared"`
	Pinned bool   `json:"pinned"`
	Alert  bool   `json:"alert"`
	Paused bool   `json:"alert_paused"`
}

func (p *peticion) pintarFiltro(f filtroIssues) {
	marcas := ""
	if f.Shared {
		marcas += "  compartido"
	}
	if f.Pinned {
		marcas += "  fijado"
	}
	switch {
	case f.Paused:
		marcas += p.tr("  aviso en pausa: más de 500 resultados, estrecha la búsqueda")
	case f.Alert:
		marcas += p.tr("  con aviso")
	}
	p.di("%s  %s  %s%s", linea(f.ID), linea(f.Name), linea(f.Query), marcas)
}

// rutaFiltro es la del filtro que nombran los dos primeros argumentos.
func (p *peticion) rutaFiltro() (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	if !reID.MatchString(p.args[1]) {
		return "", fallo(salidaUso, "El id del filtro es el que enseña «issue filtros».")
	}
	return ruta + "/issue-filters/" + p.args[1], nil
}

func (p *peticion) filtros() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/issue-filters", q, "No hay filtros guardados.", p.pintarFiltro)
}

func (p *peticion) filtroCrear() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	nombre, buscar := p.valores["nombre"], p.valores["buscar"]
	if nombre == "" || buscar == "" {
		return fallo(salidaUso, "Faltan --nombre y --buscar.")
	}
	cuerpo := map[string]any{"name": nombre, "query": buscar, "shared": p.marcas["compartido"], "pinned": p.marcas["fijado"]}
	return hecho(p, http.MethodPost, ruta+"/issue-filters", nil, cuerpo, func(f filtroIssues) {
		p.pintarFiltro(f)
		p.paraDeshacer("issue filtro borrar", p.args[0], f.ID)
	})
}

func (p *peticion) filtroEditar() error {
	ruta, err := p.rutaFiltro()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["nombre"]; ok {
		cuerpo["name"] = v
	}
	if v, ok := p.valores["buscar"]; ok {
		cuerpo["query"] = v
	}
	if v, ok := p.valores["fijado"]; ok {
		if v != "si" && v != "no" {
			return fallo(salidaUso, "--fijado es «si» o «no».")
		}
		cuerpo["pinned"] = v == "si"
	}
	if len(cuerpo) == 0 {
		return fallo(salidaUso, "Di qué cambiar: --nombre, --buscar o --fijado.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, p.pintarFiltro)
}

func (p *peticion) filtroBorrar() error {
	ruta, err := p.rutaFiltro()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Filtro borrado.") })
}

func (p *peticion) filtroAviso() error {
	ruta, err := p.rutaFiltro()
	if err != nil {
		return err
	}
	metodo, queda := http.MethodPut, "encendido"
	switch p.args[2] {
	case "si":
	case "no":
		metodo, queda = http.MethodDelete, "apagado"
	default:
		return fallo(salidaUso, "Di «si» o «no».")
	}
	return hecho(p, metodo, ruta+"/alert", nil, nil, func(struct{}) { p.di("Aviso %s.", queda) })
}
