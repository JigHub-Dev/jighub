package terminal

// jh por-que: las fuentes de «¿por qué esto es así?» (internal/api/porque_codigo.go).

import (
	"cmp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (p *peticion) porQue() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	pedido, err := pedidoDe(p.args[1])
	if err != nil {
		return err
	}
	q := url.Values{"path": {pedido.ruta}}
	if pedido.desde > 0 {
		q.Set("lines", strconv.Itoa(pedido.desde)+"-"+strconv.Itoa(pedido.hasta))
	}
	if v := p.valores["simbolo"]; v != "" {
		q.Set("symbol", v)
	}
	p.troncoLeido(q)
	if v, ok := p.valores["en"]; ok {
		ref, _, err := cambioOMarcador(strings.TrimPrefix(v, "@"), "--en")
		if err != nil {
			return err
		}
		q.Set("at", ref)
	}
	relations := map[string]string{"wrote_lines": p.tr("escribió las líneas"), "cites_lines": p.tr("cita las líneas"),
		"linked": p.tr("enlazado de su cambio"), "touched_file": p.tr("tocó el archivo"), "mentions": p.tr("lo nombra")}
	return leer(p, base+"/why", q, func(x struct {
		Path     string `json:"path"`
		FromLine int    `json:"from_line"`
		ToLine   int    `json:"to_line"`
		Symbol   string `json:"symbol"`
		At       string `json:"at"`
		Sources  []struct {
			Relation string    `json:"relation"`
			Ref      string    `json:"ref"`
			Title    string    `json:"title"`
			Text     string    `json:"text"`
			Author   string    `json:"author"`
			Date     time.Time `json:"date"`
			URL      string    `json:"url"`
		} `json:"sources"`
		Partial []string `json:"partial"`
	}) {
		what := linea(x.Path)
		if x.FromLine > 0 {
			what += ":" + strconv.Itoa(x.FromLine) + "-" + strconv.Itoa(x.ToLine)
		}
		if x.Symbol != "" {
			what += " (" + linea(x.Symbol) + ")"
		}
		if len(x.Sources) == 0 {
			p.di("No hay fuentes que expliquen %s en %s.", what, linea(x.At))
		} else {
			p.di("Fuentes sobre %s en %s:", what, linea(x.At))
		}
		for _, f := range x.Sources {
			day := ""
			if !f.Date.IsZero() {
				day = f.Date.UTC().Format(time.DateOnly)
			}
			p.di("%s", partes(relations[f.Relation], linea(f.Ref), linea(f.Title), linea(f.Author), day))
			if text := linea(f.Text); text != "" {
				p.di("  | %s", text)
			}
			p.di("  %s", linea(f.URL))
		}
		if len(x.Partial) > 0 {
			partes := make([]string, len(x.Partial))
			for i, parte := range x.Partial {
				partes[i] = p.tr(cmp.Or(partesSinMirar[parte], parte))
			}
			p.di("No se miró entero: %s.", linea(strings.Join(partes, "; ")))
		}
	})
}

// partesSinMirar son los nombres que da la API a lo que no se miró entero, dichos como en la web.
var partesSinMirar = map[string]string{
	"changes":       "los cambios del archivo",
	"conversations": "las conversaciones sobre él",
	"documents":     "los documentos y la wiki",
	"attempts":      "lo que se intentó y no funcionó",
	"limit":         "más fuentes de las que caben",
}
