package terminal

import "strings"

// Los cambios enlazados a un issue y las dos formas de cerrarlo atando el cierre a uno: «issue cerrar --por-cambio @N» y
// «--sin-pruebas» (PATCH …/issues/{n} con resolved_by o without_tests).

type cambioDeIssue struct {
	Tx         uint64 `json:"tx"`
	Rel        string `json:"rel"`
	State      string `json:"state"`
	Project    string `json:"project"`
	NotClosed  string `json:"not_closed"`
	WaitsGreen bool   `json:"waits_green"`
}

func (p *peticion) cambiosDe(i issue) {
	for _, l := range i.Lands {
		if l.Tx == 0 { // de un proyecto que no se puede leer
			continue
		}
		nota, donde := "", ""
		switch {
		case l.NotClosed != "":
			nota = p.tr(" · no lo cerró: «issue cerrar --por-cambio»")
		case l.WaitsGreen:
			nota = p.tr(" · espera verde")
		}
		if l.Project != "" {
			donde = linea(l.Project)
		}
		p.di("Cambio: %s@%d (%s, %s)%s", donde, l.Tx, linea(l.Rel), p.enClaro(l.State), nota)
	}
}

// atarCierre pone en el cambio al issue lo de --por-cambio y --sin-pruebas.
func (p *peticion) atarCierre(in map[string]any) error {
	v, por := p.valores["por-cambio"]
	sin := p.marcas["sin-pruebas"]
	if !por && !sin {
		if p.valores["de"] != "" {
			return uso("--de va con --por-cambio.")
		}
		return nil
	}
	_, duplicado := p.valores["duplicado-de"]
	switch {
	case por && sin:
		return uso("Usa --por-cambio o --sin-pruebas, no los dos.")
	case duplicado || p.valores["motivo"] == "not_planned":
		return uso("--por-cambio y --sin-pruebas cierran como resuelto.")
	case !por && p.valores["de"] != "":
		return uso("--de va con --por-cambio.")
	}
	if sin {
		in["without_tests"] = true
		return nil
	}
	n, err := numero(strings.TrimPrefix(v, "@"), "--por-cambio")
	if err != nil {
		return err
	}
	in["resolved_by"] = n
	if de := p.valores["de"]; de != "" {
		in["resolved_by_project"] = de
	}
	return nil
}
