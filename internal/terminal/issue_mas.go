package terminal

// Fijar, sub-issues y dependencias: el mismo PATCH del issue. Quién puede lo decide el servidor. Bloquear la conversación es
// moderar y no está aquí: aquí solo se enseña si lo está.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type issueRef struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

// relaciones escribe lo que el issue tenga de fijado, bloqueo y relaciones.
func (p *peticion) relaciones(i issue) {
	if i.DuplicateOf > 0 {
		p.di("Duplicado de #%d.", i.DuplicateOf)
	}
	if i.Pinned {
		p.di("Fijado.")
	}
	if i.Locked {
		p.di("%s", partes(p.tr("Conversación bloqueada"), linea(i.LockReason)))
	}
	if i.Parent > 0 {
		p.di("Parte de #%d.", i.Parent)
	}
	for _, r := range i.SubIssues {
		p.di("Sub-issue #%d (%s): %s", r.Number, p.enClaro(r.State), linea(r.Title))
	}
	for _, r := range i.BlockedBy {
		p.di("Lo bloquea #%d (%s): %s", r.Number, p.enClaro(r.State), linea(r.Title))
	}
	p.relacionesFuera(i.Relations)
	for _, a := range i.PreviousParents {
		como := p.tr("lo sustituyó")
		if a.Removed {
			como = p.tr("lo quitó")
		}
		p.di("Antes fue sub-issue de %s#%d; %s %s (%s)", linea(a.Project), a.Number, como, linea(a.ReplacedBy), linea(a.ReplacedAt))
	}
	for _, a := range i.PreviousBlockers {
		p.di("Antes lo bloqueaba %s#%d; %s quitó el bloqueo (%s)", linea(a.Project), a.Number, linea(a.RemovedBy), linea(a.RemovedAt))
	}
}

// issuePatch cambia el issue de los dos primeros argumentos.
func (p *peticion) issuePatch(in map[string]any, pintar func(issue)) error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, pintar)
}

func (p *peticion) issueFijar() error {
	return p.issuePatch(map[string]any{"pinned": true}, func(i issue) { p.di("El issue #%d quedó fijado.", i.Number) })
}

func (p *peticion) issueDesfijar() error {
	return p.issuePatch(map[string]any{"pinned": false}, func(i issue) { p.di("El issue #%d ya no está fijado.", i.Number) })
}

func (p *peticion) issuePadre() error {
	padre := uint64(0)
	if v := p.args[2]; v != "ninguno" {
		var err error
		if padre, err = numero(strings.TrimPrefix(v, "#"), "El padre (o «ninguno»)"); err != nil {
			return err
		}
	}
	return p.issuePatch(map[string]any{"parent": padre}, func(i issue) {
		if i.Parent == 0 {
			p.di("El issue #%d no es parte de otro.", i.Number)
			return
		}
		p.di("El issue #%d es parte de #%d.", i.Number, i.Parent)
	})
}

func (p *peticion) issueDepende() error {
	poner, quitar, err := p.ponerQuitar()
	if err != nil {
		return err
	}
	in := map[string]any{}
	for campo, lista := range map[string][]string{"add_blocked_by": poner, "remove_blocked_by": quitar} {
		var ns []uint64
		for _, x := range lista {
			n, err := numero(strings.TrimPrefix(x, "#"), "Cada issue")
			if err != nil {
				return err
			}
			ns = append(ns, n)
		}
		if len(ns) > 0 {
			in[campo] = ns
		}
	}
	return p.issuePatch(in, func(i issue) {
		var de []string
		for _, r := range i.BlockedBy {
			de = append(de, "#"+strconv.Itoa(r.Number))
		}
		p.di("Al issue #%d lo bloquean: %s", i.Number, p.enumera(de, ""))
	})
}

type arbolIssues struct {
	Total     int  `json:"total"`
	Closed    int  `json:"closed"`
	Truncated bool `json:"truncated"`
	SubIssues []struct {
		issueRef
		Project string `json:"project"` // slug, si es de otro proyecto
		Depth   int    `json:"depth"`
		Total   int    `json:"sub_issues_total"`
		Closed  int    `json:"sub_issues_closed"`
	} `json:"sub_issues"`
}

func (p *peticion) issueArbol() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/sub-issues", nil, func(a arbolIssues) {
		if len(a.SubIssues) == 0 {
			p.di("No tiene sub-issues.")
			return
		}
		p.di("%d de %d cerrados.", a.Closed, a.Total)
		for _, n := range a.SubIssues {
			abajo := ""
			if n.Total > 0 {
				abajo = " [" + strconv.Itoa(n.Closed) + "/" + strconv.Itoa(n.Total) + "]"
			}
			p.di("%s%s#%d (%s)%s %s", strings.Repeat("  ", max(n.Depth-1, 0)), linea(n.Project), n.Number, p.enClaro(n.State), abajo, linea(n.Title))
		}
		if a.Truncated {
			p.di("Hay más: el árbol está recortado.")
		}
	})
}

func (p *peticion) issueOrdenar() error {
	var orden []uint64
	for _, x := range strings.Split(p.args[2], ",") {
		n, err := numero(strings.TrimPrefix(strings.TrimSpace(x), "#"), "Cada sub-issue")
		if err != nil {
			return err
		}
		orden = append(orden, n)
	}
	return p.issuePatch(map[string]any{"sub_issues_order": orden}, func(i issue) {
		var de []string
		for _, r := range i.SubIssues {
			de = append(de, "#"+strconv.Itoa(r.Number))
		}
		p.di("Los sub-issues de #%d quedan así: %s", i.Number, p.enumera(de, ""))
	})
}

func (p *peticion) issueMapa() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := strings.TrimSpace(p.valores["hito"]); v != "" {
		q.Set("milestone", v)
	}
	type mapa struct {
		Truncated bool `json:"truncated"`
		Issues    []struct {
			Project       string   `json:"project"`
			Number        int      `json:"number"`
			Title         string   `json:"title"`
			Step          int      `json:"step"`
			WaitsFor      []int    `json:"waits_for"`
			WaitsForOther []string `json:"waits_for_other"`
		} `json:"issues"`
	}
	return leer(p, base+"/issue-map", q, func(m mapa) {
		if len(m.Issues) == 0 {
			p.di("No hay dependencias abiertas.")
			return
		}
		paso := 0
		for _, n := range m.Issues {
			if n.Step != paso {
				paso = n.Step
				if paso == 1 {
					p.di("Paso 1, se puede empezar ya:")
				} else {
					p.di("Paso %d:", paso)
				}
			}
			var espera []string
			for _, w := range n.WaitsFor {
				espera = append(espera, "#"+strconv.Itoa(w))
			}
			for _, w := range n.WaitsForOther {
				espera = append(espera, linea(w))
			}
			cola := ""
			if len(espera) > 0 {
				cola = p.tr(" (espera a ") + p.enumera(espera, "") + ")"
			}
			p.di("  %s#%d %s%s", linea(n.Project), n.Number, linea(n.Title), cola)
		}
		if m.Truncated {
			p.di("Hay más dependencias: el mapa está incompleto.")
		}
	})
}
