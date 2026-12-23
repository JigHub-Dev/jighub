package terminal

// «que-puedo»: lo primero que se pregunta al llegar a un proyecto o a una organización, sobre GET …/what-can-i-do.

import (
	"strings"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

func ordenesQuePuedo() []orden {
	return []orden{
		{ruta: "que-puedo", args: "<organización | org/proyecto>", n: 1, hacer: (*peticion).quePuedo,
			ayuda: "Al llegar a un proyecto o a una organización: qué puedes y qué no con tu token, por qué no y a quién pedirlo. De un proyecto,\ntambién cómo se contribuye e issues para empezar.\n«Hacer triaje» (ordenar issues ajenos) es project.land, que aquí sale como «Entrar cambios al tronco»."},
	}
}

func (p *peticion) quePuedo() error {
	if !strings.Contains(p.args[0], "/") {
		return p.quePuedoOrg()
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/what-can-i-do", nil, func(x struct {
		Archived bool   `json:"archived"`
		Role     string `json:"role"`
		You      *struct {
			Handle      string `json:"handle"`
			Responsible string `json:"responsible"`
		} `json:"you"`
		Can []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
		} `json:"can"`
		Cannot []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
			How        string `json:"how"`
		} `json:"cannot"`
		Contribute struct {
			RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
			Jig                   string `json:"jig"`
			Issues                bool   `json:"issues"`
			Guides                []struct {
				Path string `json:"path"`
				From string `json:"from"`
			} `json:"guides"`
		} `json:"contribute"`
		Starters []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
		} `json:"starters"`
		PeopleOnly []string `json:"people_only"`
		OrgOwners  []string `json:"org_owners"`
	}) {
		yo, proyecto := terminalid.Nombre, linea(p.args[0])
		rol := "sin rol en el proyecto"
		if x.Role != "" {
			rol = "rol " + rolDicho(x.Role)
		}
		if y := x.You; y != nil {
			rol += ", como @" + linea(y.Handle)
			if y.Responsible != "" {
				rol += " (a cargo de @" + linea(y.Responsible) + ")"
			}
		}
		p.di("%s: %s.", proyecto, rol)
		if x.Archived {
			p.di("El proyecto está archivado: es de solo lectura.")
		}
		puede := map[string]bool{}
		if len(x.Can) > 0 {
			p.di("\nPuedes:")
		}
		for _, a := range x.Can {
			puede[a.Permission] = true
			p.di("  %s (%s)", linea(a.Label), linea(a.Permission))
		}
		if len(x.Cannot) > 0 {
			p.di("\nNo puedes:")
		}
		for _, a := range x.Cannot {
			p.di("  %s (%s): %s", linea(a.Label), linea(a.Permission), linea(a.How))
		}

		c := x.Contribute
		p.di("\nCómo se contribuye:")
		switch {
		case (puede["project.land"] || puede["project.propose"]) && p.soloRecibe(base):
			p.di("  Solo recibe. %s", authz.ReceiveOnlyPhrase)
		case puede["project.land"] && c.Jig != "none":
			p.di("  Puedes entrar cambios. Antes: %s puedo-entrar %s. Las órdenes de jig: %s proyecto primeros-pasos %s.", yo, proyecto, yo, proyecto)
		case puede["project.land"]:
			p.di("  Puedes entrar cambios (esta instalación no ofrece jig desde fuera): %s escribir.", yo)
		case puede["project.propose"]:
			p.comoProponer(proyecto)
		default:
			p.di("  Ahora no puedes entrar ni proponer cambios aquí.")
		}
		if c.RequiresAcceptedIssue {
			p.di("  Una propuesta necesita un issue aceptado.")
		}
		if puede["project.comment"] && c.Issues {
			p.di("  Puedes abrir y comentar issues: %s issue abrir.", yo)
		}
		if len(c.Guides) > 0 {
			nombres := make([]string, len(c.Guides))
			for i, g := range c.Guides {
				nombres[i] = linea(g.Path)
				if g.From != "" {
					nombres[i] += " (de " + linea(g.From) + ")"
				}
			}
			p.di("  Lee antes sus reglas (%s contribuir %s): %s.", yo, proyecto, strings.Join(nombres, ", "))
		}
		if len(x.Starters) > 0 {
			p.di("\nPara empezar (%s issue ver %s <número>):", yo, proyecto)
			for _, i := range x.Starters {
				p.di("  #%d %s", i.Number, linea(i.Title))
			}
		}
		if len(x.PeopleOnly) > 0 {
			p.di("\nSolo puede una persona:")
			for _, s := range x.PeopleOnly {
				p.di("  %s", linea(s))
			}
		}
		if len(x.Cannot) > 0 {
			p.duenos(x.OrgOwners)
		}
	})
}

func (p *peticion) duenos(handles []string) {
	if len(handles) == 0 {
		return
	}
	nombres := make([]string, len(handles))
	for i, h := range handles {
		nombres[i] = "@" + linea(h)
	}
	p.di("\nDueños de la organización: %s.", strings.Join(nombres, ", "))
}

func (p *peticion) quePuedoOrg() error {
	ruta, err := p.rutaOrg("/what-can-i-do")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Org  string `json:"org"`
		Role string `json:"role"`
		Can  []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
		} `json:"can"`
		Cannot []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
			How        string `json:"how"`
		} `json:"cannot"`
		Owners []string `json:"org_owners"`
	}) {
		p.di("%s: rol %s.", linea(x.Org), rolDicho(x.Role))
		if len(x.Can) > 0 {
			p.di("\nPuedes:")
		}
		for _, a := range x.Can {
			p.di("  %s (%s)", linea(a.Label), linea(a.Permission))
		}
		if len(x.Cannot) > 0 {
			p.di("\nNo puedes:")
		}
		for _, a := range x.Cannot {
			p.di("  %s (%s): %s", linea(a.Label), linea(a.Permission), linea(a.How))
		}
		p.duenos(x.Owners)
	})
}
