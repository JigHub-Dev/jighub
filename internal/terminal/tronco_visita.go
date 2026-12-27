package terminal

// «jh tronco novedades» (lo nuevo desde la última visita) y «jh esperar ruta» (aguardar a que un cambio toque una ruta).

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/declarado"
	"jighub/internal/espera"
	"jighub/internal/firmado"
)

type cambioBreve struct {
	Tx               uint64 `json:"tx"`
	Kind             string `json:"kind"`
	Agent            string `json:"agent"`
	Motive           string `json:"motive"`
	declarado.Campos        // solo en un cambio subido con jig
	firmado.Otros           // en lo unido desde una propuesta
}

func (p *peticion) diCambioBreve(c cambioBreve) {
	marca := ""
	if c.Kind == "revert" {
		marca = p.tr(" [reversión]")
	}
	p.di("@%s%s%s %s: %s", n10(c.Tx), marca, c.Marcas(), linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive))
}

func (p *peticion) troncoNovedades() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/trunk/visit"
	err = leer(p, ruta, nil, func(x struct {
		LastSeenAt *time.Time    `json:"last_seen_at"`
		NewChanges int           `json:"new_changes"`
		More       bool          `json:"more"`
		CompareURL string        `json:"compare_url"`
		Changes    []cambioBreve `json:"changes"`
	}) {
		switch {
		case x.LastSeenAt == nil:
			p.di("Todavía no diste este tronco por visto: con --visto se empieza a contar desde ahora.")
		case x.NewChanges == 0:
			p.di("Nada nuevo desde %s.", x.LastSeenAt.Local().Format("2006-01-02 15:04"))
		default:
			mas := ""
			if x.More {
				mas = p.tr(" o más")
			}
			p.di("%d cambio(s)%s desde %s.", x.NewChanges, mas, x.LastSeenAt.Local().Format("2006-01-02 15:04"))
			for _, c := range x.Changes {
				p.diCambioBreve(c)
			}
			if resto := x.NewChanges - len(x.Changes); resto > 0 {
				p.di("Y %d más antiguos.", resto)
			}
			p.di("Todo junto: %s", linea(x.CompareURL))
		}
	})
	if err != nil || !p.marcas["visto"] {
		return err
	}
	_, err = p.api(http.MethodPost, ruta, nil, nil)
	return err
}

func (p *peticion) esperarRuta() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	rel := strings.Trim(strings.TrimSpace(p.args[1]), "/")
	if rel == "" {
		return uso("Di el archivo o la carpeta que esperas, como src/web.")
	}
	var desde uint64
	if v, hay := p.valores["desde"]; hay {
		if desde, err = strconv.ParseUint(strings.TrimPrefix(v, "@"), 10, 64); err != nil {
			return uso("--desde es un cambio, como @42.")
		}
	} else {
		datos, err := p.api(http.MethodGet, base+"/trunk", nil, nil)
		if err != nil {
			return err
		}
		var t struct {
			Tip *uint64 `json:"tip"`
		}
		if json.Unmarshal(datos, &t) != nil || t.Tip == nil {
			return noSeEntiende()
		}
		desde = *t.Tip
	}
	q := url.Values{"path": {rel}, "limit": {"50"}}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, base+"/changes", q, nil)
		if err != nil {
			return vistazo{}, err
		}
		var pg pagina[cambioBreve]
		if json.Unmarshal(datos, &pg) != nil {
			return vistazo{}, noSeEntiende()
		}
		nuevos := slices.DeleteFunc(pg.Data, func(c cambioBreve) bool { return c.Tx <= desde })
		// pinta va siempre: al acabarse el tiempo también se llama.
		v := vistazo{datos: datos, pinta: func() {}, falta: p.tr("un cambio en ") + linea(rel) + " posterior a @" + n10(desde)}
		if len(nuevos) == 0 {
			return v, nil
		}
		v.acabo, v.motivo = true, espera.MotivoRutaCambiada
		v.pinta = func() {
			for _, c := range nuevos {
				p.diCambioBreve(c)
			}
			p.di("Para seguir: esperar ruta %s %s --desde @%s", linea(p.args[0]), linea(rel), n10(nuevos[0].Tx))
		}
		return v, nil
	})
}
