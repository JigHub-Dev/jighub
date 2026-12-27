package terminal

// La jerarquía de llamadas y la lectura de una sola función: lo mismo que symbol_calls y read_symbol de /mcp.

import (
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

func (p *peticion) llamadas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"name": {p.args[1]}}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v := p.valores["linea"]; v != "" {
		n, err := numero(v, "--linea")
		if err != nil {
			return err
		}
		q.Set("line", n10(n))
	}
	aQue := p.marcas["a-que"]
	if aQue {
		q.Set("direction", "callees")
	}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	type entrada struct {
		simboloJSON
		Others    []simboloJSON `json:"others"`
		Certainty string        `json:"certainty"`
		Why       string        `json:"why"`
		Count     int           `json:"count"`
		Sites     []struct {
			Line int    `json:"line"`
			Text string `json:"text"`
		} `json:"sites"`
	}
	donde := func(s simboloJSON) string { return linea(s.Path) + ":" + strconv.Itoa(s.Line) }
	return leer(p, base+"/symbols/calls", q, func(x struct {
		Tx         uint64        `json:"tx"`
		Symbol     *simboloJSON  `json:"symbol"`
		Candidates []simboloJSON `json:"candidates"`
		Calls      []entrada     `json:"calls"`
		Outside    []string      `json:"outside"`
		More       bool          `json:"more"`
		Partial    bool          `json:"partial"`
		Index      coberturaJSON `json:"index"`
		Incomplete bool          `json:"incomplete"`
	}) {
		if len(x.Candidates) == 0 {
			p.di("Ninguna función se llama así en @%d. Para buscar por parte del nombre, «simbolos».", x.Tx)
			p.cobertura(x.Index, x.Incomplete)
			return
		}
		if x.Symbol == nil {
			p.di("Hay %d definiciones con ese nombre; di cuál con --ruta y --linea:", len(x.Candidates))
			for _, s := range x.Candidates {
				p.di("%s", partes(donde(s), linea(s.Kind), s.nombre(), linea(s.Sig)))
			}
		} else {
			p.di("%s", partes(donde(*x.Symbol), linea(x.Symbol.Kind), x.Symbol.nombre(), linea(x.Symbol.Sig)))
		}
		switch {
		case len(x.Calls) == 0 && aQue:
			if x.Symbol != nil {
				p.di("No llama a nada definido en el proyecto (@%d).", x.Tx)
			}
		case len(x.Calls) == 0:
			p.di("No se ve quién la llama en @%d. Pasarla como valor no cuenta: «simbolo» enseña todos sus usos.", x.Tx)
		case aQue:
			p.di("\nLlama a (en orden; las líneas son de la función preguntada):")
		default:
			p.di("\nLa llaman:")
		}
		for _, e := range x.Calls {
			quien := partes(donde(e.simboloJSON), linea(e.Kind), e.nombre())
			if e.Name == "" {
				quien = linea(e.Path) + p.tr(", fuera de una función")
			}
			if e.Certainty != "sure" {
				quien = "posible: " + quien + " (" + linea(e.Why) + ")"
			}
			p.di("%s", quien)
			for _, o := range e.Others {
				p.di("  o %s", partes(donde(o), linea(o.Kind), o.nombre()))
			}
			for _, s := range e.Sites {
				p.di("    %d: %s", s.Line, linea(s.Text))
			}
			if e.Count > len(e.Sites) {
				p.di("    (%d llamadas en total)", e.Count)
			}
		}
		if len(x.Outside) > 0 {
			p.di("Sin definición en el proyecto: %s", linea(strings.Join(x.Outside, ", ")))
		}
		if x.More {
			p.di("Hay más de lo que se miró: la lista no está completa.")
		}
		if x.Partial {
			p.di("Algún archivo no se pudo leer a tiempo: vuelve a preguntar.")
		}
		p.cobertura(x.Index, x.Incomplete)
	})
}

// leerSimbolo es «jh leer <org/proyecto> <ruta> --simbolo Nombre»: el texto de una función o un tipo, sin el resto del archivo.
func (p *peticion) leerSimbolo() error {
	// Con JH_PROYECTO basta la ruta.
	if dicho := p.e.Var(variableProyecto); dicho != "" && len(p.args) == 1 {
		p.args = []string{dicho, p.args[0]}
	}
	if len(p.args) != 2 {
		return uso("Con --simbolo se dice el proyecto y el archivo: " + terminalid.Nombre + " leer org/proyecto ruta --simbolo Nombre")
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[1]}, "name": {p.valores["simbolo"]}}
	if v := p.valores["linea"]; v != "" {
		n, err := numero(v, "--linea")
		if err != nil {
			return err
		}
		q.Set("line", n10(n))
	}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	return conPista(leer(p, base+"/symbols/source", q, func(x struct {
		Path    string `json:"path"`
		Tx      uint64 `json:"tx"`
		Matches []struct {
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
		} `json:"matches"`
		More bool `json:"more"`
	}) {
		for _, m := range x.Matches {
			p.di("%s líneas %d-%d en @%d:", linea(x.Path), m.StartLine, m.EndLine, x.Tx)
			// El contenido es de otra persona: el filtro de salida le quita los caracteres de control.
			texto := m.Text
			if p.marcas["numeros"] {
				texto = strings.Join(numeradas(lineasDe(texto), max(m.StartLine, 1)), "\n")
			}
			p.di("%s", texto)
			if m.Truncated {
				p.di("Cortado: el resto, con «archivo ver» y el tramo.")
			}
		}
		if x.More {
			p.di("Hay más definiciones con ese nombre: acota con «Tipo.» delante o con --linea.")
		}
	}), p.tr("Los nombres que define: ")+terminalid.Nombre+" esquema "+linea(p.args[0])+" "+linea(p.args[1]))
}
