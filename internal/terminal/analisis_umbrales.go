package terminal

// Umbrales de análisis de las propuestas (internal/analysis/umbrales.go). Cómo quedan en una propuesta lo dice
// `jh propuesta falta`.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type umbral struct {
	Kind   string `json:"kind"`
	Tool   string `json:"tool,omitempty"`
	Level  string `json:"level,omitempty"`
	Min    int    `json:"min,omitempty"`
	Blocks bool   `json:"blocks,omitempty"`
	Trunk  bool   `json:"trunk,omitempty"`
}

func (p *peticion) umbralLinea(x umbral) {
	que := p.tr("nuevos: sin resultados de nivel ") + linea(x.Level) + " o peor"
	if x.Kind == "coverage" {
		que = p.tr("cobertura: al menos ") + strconv.Itoa(x.Min) + p.tr(" % de lo cambiado")
	}
	herramienta := ""
	if x.Tool != "" {
		herramienta = "herramienta " + linea(x.Tool)
	}
	bloquea := "solo avisa"
	if x.Blocks {
		bloquea = p.tr("bloquea la unión")
	}
	principal := ""
	if x.Trunk {
		principal = p.tr("también en el principal")
	}
	p.di("%s", partes(que, herramienta, bloquea, principal))
}

func (p *peticion) analisisUmbrales() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, err := p.enviar(http.MethodGet, base+"/analysis/thresholds", nil, nil, nil)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(x struct {
		Thresholds []umbral `json:"thresholds"`
	}) {
		if len(x.Thresholds) == 0 {
			p.di("El proyecto no pide ningún umbral a las propuestas.")
		}
		for _, u := range x.Thresholds {
			p.umbralLinea(u)
		}
	})
}

// claseUmbral lee «nuevos» o «cobertura».
func claseUmbral(s string) (string, error) {
	switch strings.ToLower(s) {
	case "nuevos", "findings":
		return "findings", nil
	case "cobertura", "coverage":
		return "coverage", nil
	}
	return "", uso("El umbral es «nuevos» (sin resultados nuevos) o «cobertura» (de lo cambiado).")
}

func (p *peticion) analisisUmbral() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	clase, err := claseUmbral(p.args[1])
	if err != nil {
		return err
	}
	u := umbral{Kind: clase, Tool: p.valores["herramienta"], Level: p.valores["nivel"], Blocks: p.marcas["bloquear"], Trunk: p.marcas["principal"]}
	if v, ok := p.valores["minimo"]; ok {
		n, err := numero(strings.TrimSuffix(v, "%"), "--minimo")
		if err != nil {
			return err
		}
		u.Min = int(min(n, 101))
	}
	if clase == "coverage" && u.Min == 0 {
		return uso("Falta --minimo: el porcentaje de las líneas cambiadas que tiene que estar cubierto.")
	}
	return hecho(p, http.MethodPut, base+"/analysis/thresholds", nil, u, p.umbralLinea)
}

func (p *peticion) analisisSinUmbral() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	clase, err := claseUmbral(p.args[1])
	if err != nil {
		return err
	}
	q := url.Values{"kind": {clase}, "tool": {p.valores["herramienta"]}}
	return hecho(p, http.MethodDelete, base+"/analysis/thresholds", q, nil, func(struct{}) { p.di("Umbral quitado.") })
}

// analisisAvisar pide o deja los avisos de cobertura que baja y errores nuevos.
func (p *peticion) analisisAvisar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var on bool
	switch strings.ToLower(p.args[1]) {
	case "si", "sí":
		on = true
	case "no":
	default:
		return uso("Di «si» o «no».")
	}
	return hecho(p, http.MethodPut, base+"/analysis/follow", nil, map[string]bool{"follow": on}, func(struct{}) {
		if on {
			p.di("Te avisaremos cuando baje la cobertura o aparezcan errores nuevos.")
		} else {
			p.di("Ya no te avisaremos.")
		}
	})
}
