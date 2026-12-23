package terminal

// Poner al día una propuesta y aplicar sugerencias de código, en una propuesta o en un cambio @N. Quién puede lo decide el
// servidor.

import (
	"net/http"
	"strconv"
	"strings"
)

func ordenesSugerencias() []orden {
	return []orden{
		{ruta: "propuesta desencadenar", args: "<org/proyecto> <número>", opts: "--de V", n: 2, valores: []string{"de"}, hacer: (*peticion).propuestaDesencadenar,
			ayuda: "Quita una propuesta de su cadena cuando la de abajo se cerró sin entrar: pasa a ir sobre el tronco en una versión nueva."},
		{ruta: "propuesta al-dia", args: "<org/proyecto> <número>", opts: "--de V", n: 2, valores: []string{"de"}, hacer: (*peticion).propuestaAlDia,
			ayuda: "Pone la propuesta al día sobre la punta del tronco, en una versión nueva. --de es la versión de la que partes."},
		{ruta: "propuesta sugerencias", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaSugerencias, ayuda: "Las sugerencias de código sin resolver de una propuesta."},
		{ruta: "propuesta aplicar", args: "<org/proyecto> <número>", opts: "--de V --cuales ID:REV[:BLOQUE],... [--motivo TEXTO] [--permitir-secretos RUTA,...]", n: 2, valores: []string{"de", "cuales", "motivo", "permitir-secretos"}, hacer: (*peticion).propuestaAplicar,
			ayuda: "Aplica sugerencias en una versión nueva: todas o ninguna. ID, REV y BLOQUE salen de «propuesta sugerencias»."},
		{ruta: "cambio sugerencias", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioSugerencias, ayuda: "Las sugerencias de código sin resolver de un cambio."},
		{ruta: "cambio aplicar", args: "<org/proyecto> <@N>", opts: "--cuales ID:REV[:BLOQUE],... [--motivo TEXTO] [--permitir-secretos RUTA,...]", n: 2, valores: []string{"cuales", "motivo", "permitir-secretos"}, hacer: (*peticion).cambioAplicar,
			ayuda: "Aplica sugerencias como un cambio nuevo del tronco: todas o ninguna."},
	}
}

func (p *peticion) versionDeAPartir() (uint64, error) {
	if p.valores["de"] == "" {
		return 0, uso("Falta --de: la versión de la propuesta que miraste (la ves con «propuesta ver»).")
	}
	return numero(p.valores["de"], "--de")
}

func (p *peticion) propuestaAlDia() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	de, err := p.versionDeAPartir()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/update", nil, map[string]any{"version": de}, func(x propuesta) {
		p.di("Propuesta #%d al día sobre @%d, versión %d.", x.Number, x.BaseTx, x.Version)
	})
}

func (p *peticion) propuestaDesencadenar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	de, err := p.versionDeAPartir()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/unstack", nil, map[string]any{"version": de}, func(x propuesta) {
		p.di("Propuesta #%d fuera de la cadena: va sobre el tronco, versión %d.", x.Number, x.Version)
	})
}

type sugerencias struct {
	Version     int  `json:"version"`
	More        bool `json:"more"`
	Suggestions []struct {
		ID         string   `json:"id"`
		Rev        int      `json:"rev"`
		Block      int      `json:"block"`
		Path       string   `json:"path"`
		Start      int      `json:"start"`
		Line       int      `json:"line"`
		By         string   `json:"by"`
		Original   string   `json:"original"`
		Lines      []string `json:"lines"`
		HiddenText bool     `json:"hidden_text"`
	} `json:"suggestions"`
}

func (p *peticion) verSugerencias(donde func() (string, error)) error {
	ruta, err := donde()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/suggestions", nil, func(x sugerencias) {
		if len(x.Suggestions) == 0 {
			p.di("No hay sugerencias sin resolver.")
		}
		if x.Version > 0 && len(x.Suggestions) > 0 {
			p.di("Versión %d de la propuesta (--de %d).", x.Version, x.Version)
		}
		for _, s := range x.Suggestions {
			donde := linea(s.Path) + ":" + strconv.Itoa(s.Line)
			if s.Start > 0 && s.Start < s.Line {
				donde = linea(s.Path) + ":" + strconv.Itoa(s.Start) + "-" + strconv.Itoa(s.Line)
			}
			cual := linea(s.ID) + ":" + strconv.Itoa(s.Rev)
			if s.Block > 0 {
				cual += ":" + strconv.Itoa(s.Block)
			}
			p.di("\n%s", partes(cual, donde, "de "+arroba(s.By)))
			p.escondido(s.HiddenText)
			p.di("Ahora:")
			p.cuerpo(s.Original)
			p.di("Propone:")
			p.cuerpo(strings.Join(s.Lines, "\n"))
		}
		if x.More {
			p.di("(hay hilos más antiguos que no se miraron)")
		}
	})
}

func (p *peticion) propuestaSugerencias() error { return p.verSugerencias(p.propuestaRuta) }
func (p *peticion) cambioSugerencias() error    { return p.verSugerencias(p.cambioRuta) }

// cuales lee --cuales: ID:REV o ID:REV:BLOQUE, separadas por comas.
func (p *peticion) cuales() ([]map[string]any, error) {
	mal := uso("--cuales es ID:REV (o ID:REV:BLOQUE) separadas por comas; salen de «sugerencias».")
	if p.valores["cuales"] == "" {
		return nil, mal
	}
	var out []map[string]any
	for _, v := range strings.Split(p.valores["cuales"], ",") {
		partes := strings.Split(strings.TrimSpace(v), ":")
		if len(partes) < 2 || len(partes) > 3 || partes[0] == "" {
			return nil, mal
		}
		rev, err := strconv.Atoi(partes[1])
		if err != nil || rev < 0 {
			return nil, mal
		}
		s := map[string]any{"id": partes[0], "rev": rev}
		if len(partes) == 3 {
			bloque, err := strconv.Atoi(partes[2])
			if err != nil || bloque < 0 {
				return nil, mal
			}
			s["block"] = bloque
		}
		out = append(out, s)
	}
	return out, nil
}

func (p *peticion) conMotivo(in map[string]any) map[string]any {
	if why := p.valores["motivo"]; why != "" {
		in["motive"] = why
	}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	return in
}

func (p *peticion) propuestaAplicar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	de, err := p.versionDeAPartir()
	if err != nil {
		return err
	}
	cuales, err := p.cuales()
	if err != nil {
		return err
	}
	in := p.conMotivo(map[string]any{"version": de, "suggestions": cuales})
	return hecho(p, http.MethodPost, ruta+"/suggestions", nil, in, func(x propuesta) {
		p.di("Aplicadas en la versión %d de la propuesta #%d.", x.Version, x.Number)
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}

func (p *peticion) cambioAplicar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	cuales, err := p.cuales()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/suggestions", nil, p.conMotivo(map[string]any{"suggestions": cuales}), func(x struct {
		Tx      uint64 `json:"tx"`
		Pending string `json:"pending_approval"`
		URL     string `json:"url"`
		Next    string `json:"next"`
	}) {
		if x.Pending != "" {
			p.di("No entró todavía: espera la aprobación %s.", linea(x.Pending))
			if x.Next != "" {
				p.di("%s", linea(x.Next))
			}
			return
		}
		p.di("Aplicadas en @%d.", x.Tx)
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}
