package terminal

// En qué vas (docs/diseno/AVANCE-DE-AGENTES.md): una línea corta para el enjambre y si estás atascado. Va sola con «enjambre
// avance» o viaja con «cola renovar» y «esperar» (--avance, --atascado). No alarga ninguna toma.

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

const ayudaAvance = "\n--avance T dice en qué vas (hasta 100 caracteres) a quien mira el enjambre; --atascado, que no puedes seguir solo."

// avanceDicho es lo que un agente dice de sí. Es texto suyo.
type avanceDicho struct {
	Agent     string    `json:"agent"`
	Doing     string    `json:"doing"`
	Stuck     bool      `json:"stuck"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// frase es la línea como se enseña: entre comillas y como dicha por él.
func (a avanceDicho) frase() string {
	switch {
	case a.Stuck && a.Doing != "":
		return "dice que está atascado: «" + linea(a.Doing) + "»"
	case a.Stuck:
		return "dice que está atascado"
	}
	return "dice: «" + linea(a.Doing) + "»"
}

// conAvance añade --avance y --atascado a órdenes que ya llevan <org/proyecto> primero: la línea viaja con ellas.
func conAvance(os []orden) []orden {
	for i := range os {
		os[i].valores = append(slices.Clone(os[i].valores), "avance")
		os[i].marcas = append(slices.Clone(os[i].marcas), "atascado")
		os[i].opts = strings.TrimSpace(os[i].opts + " [--avance T] [--atascado]")
		os[i].ayuda += ayudaAvance
	}
	return os
}

func (p *peticion) enjambreAvance() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto := ""
	if len(p.args) > 1 {
		texto = p.args[1]
	}
	cuerpo := map[string]any{"doing": texto, "stuck": p.marcas["atascado"]}
	if v := p.valores["agente"]; v != "" {
		cuerpo["agent"] = strings.TrimPrefix(v, "@")
	}
	return hecho(p, http.MethodPost, base+"/swarm/progress", nil, cuerpo, func(x avanceDicho) {
		if x.Doing == "" && !x.Stuck {
			p.di("Retirado: ya no se ve en qué vas.")
			return
		}
		p.di("Apuntado para %s hasta %s: %s.", linea(x.Agent), fecha(x.ExpiresAt), x.frase())
	})
}

// decirAvance manda la línea que viaja con una espera. Si no se puede, lo dice y la espera sigue.
func (p *peticion) decirAvance() {
	texto, atascado := p.valores["avance"], p.marcas["atascado"]
	if texto == "" && !atascado {
		return
	}
	base, err := p.proyecto(0)
	if err == nil {
		_, err = p.api(http.MethodPost, base+"/swarm/progress", nil, map[string]any{"doing": texto, "stuck": atascado})
	}
	if err != nil {
		p.avisa(p.tr("No se guardó tu línea: ") + linea(err.Error()))
	}
}
