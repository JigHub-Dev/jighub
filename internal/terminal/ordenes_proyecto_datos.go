package terminal

// Lo que faltaba de un proyecto: cómo citarlo, las corridas del verificador y los comentarios borrados.

import (
	"strconv"

	"jighub/internal/terminalid"
)

func ordenesProyectoDatos() []orden {
	return []orden{
		{ruta: "citar", args: "<org/proyecto>", n: 1, hacer: (*peticion).citar, ayuda: "Cómo citar el proyecto, en texto y en BibTeX."},
		{ruta: "verificacion corridas", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).verificacionCorridas,
			ayuda: "Las corridas del verificador, con hasta qué cambio llegó cada una, si pasó y cuánto tardó."},
		{ruta: "papelera", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).papelera,
			ayuda: "Los comentarios borrados que aún no se eliminaron, con quién los borró y cuándo se van del todo. Pide los ajustes del proyecto.\nLas etiquetas, hitos, filtros, reglas y demás que quitaron los agentes se ven y se devuelven con «quitado»."},
	}
}

func (p *peticion) citar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/citation", nil, func(x struct {
		Text   string `json:"text"`
		BibTeX string `json:"bibtex"`
	}) {
		p.cuerpo(x.Text)
		p.cuerpo(x.BibTeX)
	})
}

func (p *peticion) verificacionCorridas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	falladas := false
	err = lista(p, base+"/verification/runs", q, "El verificador aún no ha corrido.", func(x struct {
		Run    uint64 `json:"run_id"`
		At     string `json:"at"`
		Tip    uint64 `json:"tip"`
		OK     bool   `json:"ok"`
		Scope  string `json:"scope"`
		Ms     int64  `json:"duration_ms"`
		Covers *struct {
			From uint64 `json:"from"`
			To   uint64 `json:"to"`
		} `json:"covers"`
		Failed *int `json:"failed"`
		Flaky  *int `json:"flaky"`
	}) {
		estado := p.tr("falló")
		if x.OK {
			estado = "bien"
		} else {
			falladas = true
		}
		campos := []string{linea(x.At), "@" + n10(x.Tip), estado, linea(x.Scope), strconv.FormatInt(x.Ms/1000, 10) + " s"}
		if x.Run > 0 {
			campos = append(campos, "corrida "+n10(x.Run))
		}
		if c := x.Covers; c != nil {
			campos = append(campos, "cubre @"+n10(c.From)+"..@"+n10(c.To))
		}
		if x.Failed != nil && *x.Failed > 0 {
			campos = append(campos, "pruebas falladas: "+strconv.Itoa(*x.Failed))
		}
		if x.Flaky != nil && *x.Flaky > 0 {
			campos = append(campos, "inestables: "+strconv.Itoa(*x.Flaky))
		}
		p.di("%s", partes(campos...))
	})
	if err == nil && falladas && !p.json() {
		p.di("Por qué falló, con el registro: jh verificacion por-que %s (lo que está rojo ahora), con --cambio @N (uno revertido) o con --corrida N (una de la lista).", linea(p.args[0]))
	}
	return err
}

func (p *peticion) papelera() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	// «papelera» es la de comentarios; lo que quitan los agentes (etiquetas, hitos, filtros…) está en «quitado».
	vacio := p.tr("La papelera de comentarios está vacía. Las etiquetas, hitos, filtros o reglas que quitaron los agentes: ") + terminalid.Nombre + " quitado " + p.args[0]
	return lista(p, base+"/trash", q, vacio, func(x struct {
		ID      string `json:"id"`
		Kind    string `json:"subject_kind"`
		Key     string `json:"subject_key"`
		By      string `json:"deleted_by"`
		Deleted string `json:"deleted_at"`
		Purge   string `json:"purge_at"`
	}) {
		p.di("%s", partes(linea(x.Kind), linea(x.Key), arroba(x.By), linea(x.Deleted), p.tr("se borra ")+linea(x.Purge), linea(x.ID)))
	})
}
