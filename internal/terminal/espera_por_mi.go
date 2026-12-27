package terminal

// `jh espera-por-mi`: todo lo que espera respuesta de quien tiene la sesión (GET /api/v1/user/waiting), y con qué orden se
// contesta cada cosa; y dejar algo para después. Preguntas, títulos y nombres son texto ajeno.

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"jighub/internal/terminalid"
)

func ordenesEsperaPorMi() []orden {
	filtros := "[--proyecto org/proyecto] [--tipo t] [--pospuestas]"
	valores := []string{"proyecto", "tipo"}
	return []orden{
		{ruta: "espera-por-mi quitarme", args: "<org/proyecto> <N|@N>", n: 2, hacer: (*peticion).esperaQuitarme,
			ayuda: "Quítate de una revisión que te pidieron y no te toca: el número de la propuesta o el cambio @N."},
		{ruta: "espera-por-mi cuantos", opts: filtros, valores: valores, marcas: []string{"pospuestas"}, hacer: (*peticion).esperaPorMiCuantos,
			ayuda: "Solo cuánto espera por ti: el total, con alguien parado, por tipo y lo que dejaste para después."},
		{ruta: "espera-por-mi posponer", args: "<ref>", opts: "--hasta 1h|manana|semana|FECHA", n: 1, valores: []string{"hasta"}, hacer: (*peticion).esperaPosponer,
			ayuda: "Deja para después una cosa de «espera-por-mi» (con su ref, entre comillas). Vuelve a su hora, o antes si empieza a tener a alguien\nparado. No cambia quién puede contestarla ni lo que pasa si nadie contesta."},
		{ruta: "espera-por-mi despertar", args: "<ref>", n: 1, hacer: (*peticion).esperaDespertar, ayuda: "Trae de vuelta algo que dejaste para después."},
		{ruta: "espera-por-mi", opts: filtros + " " + optPagina, valores: append(valores, paginadas...), marcas: []string{"pospuestas"}, hacer: (*peticion).esperaPorMi,
			ayuda: "Todo lo que pide respuesta a tu cuenta, una vez cada cosa y primero lo que tiene a alguien parado: qué se pide, de qué pedido es,\ndesde cuándo, qué pasa si no contestas y con qué orden se contesta. Lo que pide una persona en la web sale con su dirección.\nCon --pospuestas salen las que dejaste para después."}}
}

// esperaFiltros son los de la lista y los de la cuenta.
func (p *peticion) esperaFiltros() url.Values {
	q := url.Values{}
	if v := p.valores["proyecto"]; v != "" {
		q.Set("project", v)
	}
	if v := p.valores["tipo"]; v != "" {
		q.Set("kind", v)
	}
	if p.marcas["pospuestas"] {
		q.Set("snoozed", "true")
	}
	return q
}

func (p *peticion) esperaPorMiCuantos() error {
	q := p.esperaFiltros()
	q.Set("summary", "true")
	return leer(p, "/api/v1/user/waiting", q, func(d struct {
		Total          int            `json:"total"`
		Stopped        int            `json:"stopped"`
		Counts         map[string]int `json:"counts"`
		Snoozed        int            `json:"snoozed"`
		SnoozedStopped int            `json:"snoozed_stopped"`
	}) {
		p.di("Esperan por ti: %d, con alguien parado %d.", d.Total, d.Stopped)
		for _, k := range slices.Sorted(maps.Keys(d.Counts)) {
			if d.Counts[k] > 0 {
				p.di("  %s: %d", linea(k), d.Counts[k])
			}
		}
		if d.Snoozed > 0 {
			p.di("Para después: %d, con alguien parado %d.", d.Snoozed, d.SnoozedStopped)
		}
	})
}

func (p *peticion) esperaPosponer() error {
	hasta := p.valores["hasta"]
	if hasta == "" {
		return uso("Falta --hasta: 1h, manana, semana o una fecha RFC 3339.")
	}
	return p.esperaDejar(hasta)
}

func (p *peticion) esperaDespertar() error { return p.esperaDejar("") }

func (p *peticion) esperaDejar(hasta string) error {
	return hecho(p, http.MethodPut, "/api/v1/user/waiting/snooze", nil, map[string]any{"ref": p.args[0], "until": hasta},
		func(r struct {
			SnoozedUntil *time.Time `json:"snoozed_until"`
		}) {
			if r.SnoozedUntil == nil {
				p.di("De vuelta en tu lista.")
				return
			}
			p.di("Para después: vuelve el %s.", r.SnoozedUntil.UTC().Format("2006-01-02 15:04 UTC"))
		})
}

type esperaPorMiAPI struct {
	Items []struct {
		Ref     string `json:"ref"`
		Org     string `json:"org"`
		Project string `json:"project"`
		Ask     string `json:"ask"`
		Request *struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
			Change  uint64 `json:"change"`
			Title   string `json:"title"`
		} `json:"request"`
		Since   time.Time `json:"since"`
		Unless  string    `json:"if_unanswered"`
		Stopped bool      `json:"stopped"`
		URL     string    `json:"url"`
		Answers []struct {
			ID string `json:"id"`
			JH string `json:"jh"`
		} `json:"answers"`
	} `json:"items"`
	Total      int     `json:"total"`
	Stopped    int     `json:"stopped"`
	Snoozed    int     `json:"snoozed"`
	Left       int     `json:"left"`
	NextCursor *string `json:"next_cursor"`
	Truncated  bool    `json:"truncated"`
	Incomplete bool    `json:"incomplete"`
}

func (p *peticion) esperaPorMi() error {
	q := p.esperaFiltros()
	if v := p.valores["limite"]; v != "" {
		q.Set("limit", v)
	}
	if v := p.valores["cursor"]; v != "" {
		q.Set("cursor", v)
	}
	return leer(p, "/api/v1/user/waiting", q, p.pintarEsperaPorMi)
}

func (p *peticion) pintarEsperaPorMi(d esperaPorMiAPI) {
	switch {
	case p.marcas["pospuestas"]:
		p.di("Para después: %d, con alguien parado %d.", d.Total, d.Stopped)
	case d.Total == 0:
		p.di("No hay nada esperando por ti. Lo dejado a medias (reparos, cambios que se piden): %s retomar (una persona añade --agente NOMBRE, el de su agente).", terminalid.Nombre)
	default:
		p.di("Esperan por ti: %d, con alguien parado %d.", d.Total, d.Stopped)
	}
	for _, it := range d.Items {
		donde := p.tr("tu cuenta")
		if it.Project != "" {
			donde = linea(it.Org + "/" + it.Project)
		}
		parado := ""
		if it.Stopped {
			parado = p.tr("parado")
		}
		pedido := ""
		if q := it.Request; q != nil {
			// «#N» es un issue; «@N», un pedido automático (jh pedido visto lo toma así). De otro proyecto, con su nombre delante.
			cual := "#" + strconv.Itoa(q.Number)
			if q.Number == 0 {
				cual = "@" + strconv.FormatUint(q.Change, 10)
			}
			if q.Project != it.Org+"/"+it.Project {
				cual = linea(q.Project) + cual
			}
			pedido = p.tr("pedido ") + cual + " " + linea(q.Title)
		}
		p.di("%s", partes(donde, parado, linea(it.Ask), pedido, p.desdeCuando(it.Since)))
		p.di("  Si no contestas: %s", linea(it.Unless))
		p.di("  ref: %q", linea(it.Ref))
		var ordenes []string
		for _, a := range it.Answers {
			if a.JH != "" {
				ordenes = append(ordenes, linea(a.JH))
			}
		}
		if len(ordenes) == 0 {
			p.di("  Se contesta en %s", linea(it.URL))
			continue
		}
		for _, o := range ordenes {
			p.di("  %s", o)
		}
	}
	if d.Left > 0 && d.NextCursor != nil {
		p.di("Quedan %d más: --cursor %s", d.Left, *d.NextCursor)
	}
	if d.Snoozed > 0 && !p.marcas["pospuestas"] {
		p.di("Dejaste %d para después: --pospuestas las enseña.", d.Snoozed)
	}
	if d.Truncated {
		p.di("Hay más de lo que se cuenta: al resolver lo de arriba aparece el resto.")
	}
	if d.Incomplete {
		p.di("jig no contestó por algún proyecto: puede faltar algo.")
	}
}

// desdeCuando es desde en el idioma de quien llama.
func (p *peticion) desdeCuando(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return p.tr("desde ") + fecha(t)
}
