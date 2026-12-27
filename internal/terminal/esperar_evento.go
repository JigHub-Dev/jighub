package terminal

// «jh esperar evento»: aguarda con una sola orden a que pase algo en un proyecto (GET …/events): una edición de la wiki, una
// conversación cerrada o limitada, alguien que contribuye por primera vez, una versión. Sin --desde empieza ahora; al
// terminar, también si se acaba el tiempo, dice con qué --desde seguir sin perder nada.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/espera"
)

const porPaginaEventos = 100

var reTipoEvento = regexp.MustCompile(`^[a-z][a-z_]*(\.([a-z_]+|\*))?$`)

type eventoEsperado struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	Actor     string          `json:"actor,omitempty"`
	Tx        *int64          `json:"tx,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	Hidden    bool            `json:"hidden_text,omitempty"`
}

// tiposDeEvento lee «--tipo a.b,c.*»; vacío es cualquiera.
func tiposDeEvento(raw string) ([]string, error) {
	var out []string
	for _, t := range strings.Split(raw, ",") {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if !reTipoEvento.MatchString(t) {
			return nil, uso("--tipo son tipos de evento separados por comas, como wiki.edited o conversation.*.")
		}
		out = append(out, t)
	}
	return out, nil
}

func esDeTipo(tipos []string, tipo string) bool {
	return len(tipos) == 0 || slices.ContainsFunc(tipos, func(t string) bool {
		if prefijo, comodin := strings.CutSuffix(t, "*"); comodin {
			return strings.HasPrefix(tipo, prefijo)
		}
		return t == tipo
	})
}

func (p *peticion) esperarEvento() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	tipos, err := tiposDeEvento(p.valores["tipo"])
	if err != nil {
		return err
	}
	falta := p.tr("un evento nuevo")
	if len(tipos) > 0 {
		falta = p.tr("un evento ") + strings.Join(tipos, " o ")
	}
	cursor := p.valores["desde"]
	seguir := func() { p.di("Para seguir: esperar evento %s --desde %s", linea(p.args[0]), linea(cursor)) }
	return p.aguardar(func() (vistazo, error) {
		q := url.Values{"limit": {strconv.Itoa(porPaginaEventos)}}
		if v := p.valores["ruta"]; v != "" {
			for _, r := range strings.Split(v, ",") {
				q.Add("path", strings.TrimSpace(r))
			}
		}
		if cursor == "" {
			q.Set("start", "now")
		} else {
			q.Set("cursor", cursor)
		}
		datos, err := p.api(http.MethodGet, base+"/events", q, nil)
		if err != nil {
			return vistazo{}, err
		}
		var pg pagina[eventoEsperado]
		if json.Unmarshal(datos, &pg) != nil || pg.NextCursor == nil || *pg.NextCursor == "" {
			return vistazo{}, noSeEntiende()
		}
		cursor = *pg.NextCursor
		hallados := []eventoEsperado{}
		for _, e := range pg.Data {
			if esDeTipo(tipos, e.Type) {
				hallados = append(hallados, e)
			}
		}
		junto, err := json.Marshal(pagina[eventoEsperado]{Data: hallados, NextCursor: pg.NextCursor})
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		v := vistazo{datos: junto, falta: falta, pinta: seguir}
		if len(pg.Data) >= porPaginaEventos {
			v.paso = time.Second // queda más por leer
		}
		if len(hallados) > 0 {
			v.acabo, v.motivo = true, espera.MotivoEvento
			v.pinta = func() {
				for _, e := range hallados {
					p.pintaEventoEsperado(e)
				}
				seguir()
			}
		}
		return v, nil
	})
}

func (p *peticion) pintaEventoEsperado(e eventoEsperado) {
	var d struct {
		URL     string `json:"url"`
		Number  int64  `json:"number"`
		Page    int64  `json:"page"`
		Name    string `json:"name"`
		Limit   string `json:"limit"`
		Until   string `json:"until"`
		Subject struct {
			Kind string `json:"kind"`
			Key  string `json:"key"`
		} `json:"subject"`
	}
	_ = json.Unmarshal(e.Data, &d)
	var sobre []string
	if d.Number > 0 {
		sobre = append(sobre, "#"+strconv.FormatInt(d.Number, 10))
	}
	if e.Tx != nil {
		sobre = append(sobre, "@"+strconv.FormatInt(*e.Tx, 10))
	}
	if d.Subject.Kind != "" {
		sobre = append(sobre, linea(d.Subject.Kind)+" "+linea(d.Subject.Key))
	}
	if d.Page > 0 {
		sobre = append(sobre, p.tr("página ")+strconv.FormatInt(d.Page, 10))
	}
	if d.Name != "" {
		sobre = append(sobre, linea(d.Name))
	}
	if d.Limit != "" {
		sobre = append(sobre, linea(d.Limit)+" hasta "+linea(d.Until))
	}
	p.di("[%d] %s", e.ID, partes(append([]string{fecha(e.CreatedAt), linea(e.Type), arroba(e.Actor)}, sobre...)...))
	if d.URL != "" {
		p.di("  %s", linea(d.URL))
	}
	p.escondido(e.Hidden)
}
