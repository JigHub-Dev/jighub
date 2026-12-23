package terminal

// La papelera de un tablero y la de un proyecto: lo que los agentes quitaron.

import (
	"net/http"
	"net/url"
)

type papeleraEntrada struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	RemovedBy string `json:"removed_by"`
	RemovedAt string `json:"removed_at"`
}

var papeleraTipos = map[string]string{
	"board_item": "tarjeta", "board_field": "campo", "board_option": "opción", "board_iteration": "iteración", "board_view": "vista",
	"label": "etiqueta", "milestone": "hito", "issue_filter": "filtro", "automation_rule": "regla", "recurring_issue": "issue repetido",
	"reply_template": "plantilla de respuesta", "discussion_category": "categoría", "package_version": "versión de paquete", "analysis_report": "informe de análisis", "release_attachment": "adjunto de versión", "release_draft": "borrador de versión", "issue_type": "tipo de issue", "org_property": "propiedad",
}

func ordenesQuitado() []orden {
	const proj = "<org/proyecto>"
	return []orden{
		{ruta: "quitado", args: proj, n: 1, hacer: (*peticion).quitado,
			ayuda: "La papelera del proyecto: etiquetas, hitos, filtros, reglas, repeticiones, plantillas, categorías, versiones de paquetes, informes\nde análisis y adjuntos y borradores de versión que quitaron los agentes."},
		{ruta: "quitado restaurar", args: proj + " <id>", n: 2, hacer: (*peticion).quitadoRestaurar, ayuda: "Devuelve algo de la papelera a donde estaba."},
		{ruta: "quitado eliminar", args: proj + " <id>", n: 2, hacer: (*peticion).quitadoEliminar, ayuda: "Elimina para siempre algo de la papelera. Solo una persona."},
		{ruta: "organizacion quitado", args: "<org>", n: 1, hacer: (*peticion).orgQuitado, ayuda: "Los tipos de issue y las propiedades que quitaron los agentes."},
		{ruta: "organizacion quitado restaurar", args: "<org> <id>", n: 2, hacer: (*peticion).orgQuitadoRestaurar, ayuda: "Devuelve algo de la papelera de la organización."},
		{ruta: "organizacion quitado eliminar", args: "<org> <id>", n: 2, hacer: (*peticion).orgQuitadoEliminar, ayuda: "Elimina para siempre algo de esa papelera. Solo una persona."},
	}
}

func (p *peticion) tableroPapelera() error {
	ruta, err := p.tableroRuta("removed")
	if err != nil {
		return err
	}
	return p.listarPapelera(ruta)
}

func (p *peticion) tableroPapeleraRestaurar() error {
	ruta, err := p.tableroRuta("removed", p.args[2], "restore")
	if err != nil {
		return err
	}
	return p.restaurarPapelera(ruta)
}

func (p *peticion) tableroPapeleraEliminar() error {
	ruta, err := p.tableroRuta("removed", p.args[2])
	if err != nil {
		return err
	}
	return p.eliminarPapelera(ruta)
}

func (p *peticion) quitado() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.listarPapelera(base + "/removed")
}

func (p *peticion) quitadoRestaurar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.restaurarPapelera(base + "/removed/" + url.PathEscape(p.args[1]) + "/restore")
}

func (p *peticion) quitadoEliminar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.eliminarPapelera(base + "/removed/" + url.PathEscape(p.args[1]))
}

func (p *peticion) listarPapelera(ruta string) error {
	return leer(p, ruta, nil, func(x struct {
		Data      []papeleraEntrada `json:"data"`
		Truncated bool              `json:"truncated"`
	}) {
		if len(x.Data) == 0 {
			p.di("La papelera está vacía.")
		}
		for _, e := range x.Data {
			p.di("%s  %s  %s  (la quitó %s, %s)", linea(e.ID), papeleraTipos[e.Kind], linea(e.Name), linea(e.RemovedBy), linea(e.RemovedAt))
		}
		if x.Truncated {
			p.di("Hay más: salen las 500 más recientes (el tope). Las anteriores salen al restaurar o eliminar alguna de estas.")
		}
	})
}

func (p *peticion) restaurarPapelera(ruta string) error {
	return hecho(p, http.MethodPost, ruta, url.Values{}, map[string]any{}, func(e papeleraEntrada) {
		p.di("Restaurado: %s %s.", papeleraTipos[e.Kind], linea(e.Name))
	})
}

func (p *peticion) eliminarPapelera(ruta string) error {
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Eliminado para siempre.") })
}

func (p *peticion) orgPapeleraRuta(sigue string) (string, error) {
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("La organización se escribe con su nombre, sin proyecto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/removed" + sigue, nil
}

func (p *peticion) orgQuitado() error {
	ruta, err := p.orgPapeleraRuta("")
	if err != nil {
		return err
	}
	return p.listarPapelera(ruta)
}

func (p *peticion) orgQuitadoRestaurar() error {
	ruta, err := p.orgPapeleraRuta("")
	if err != nil {
		return err
	}
	return p.restaurarPapelera(ruta + "/" + url.PathEscape(p.args[1]) + "/restore")
}

func (p *peticion) orgQuitadoEliminar() error {
	ruta, err := p.orgPapeleraRuta("")
	if err != nil {
		return err
	}
	return p.eliminarPapelera(ruta + "/" + url.PathEscape(p.args[1]))
}
