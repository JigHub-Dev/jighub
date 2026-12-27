package terminal

// La historia de una página de la wiki (wiki/historial/<dirección>.jsonl, de la más nueva a la más vieja), para `org importar`.

import (
	"archive/zip"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	mudanzaVersionesPagina = 200     // anteriores que admite el servidor
	mudanzaHistoriaTope    = 8 << 20 // texto de las anteriores de una página, para caber en una petición
)

type mudanzaVersionWiki struct {
	Title   string    `json:"titulo"`
	Note    string    `json:"motivo"`
	Author  string    `json:"autor"`
	At      time.Time `json:"fecha"`
	Current bool      `json:"vigente"`
	Kept    bool      `json:"con_texto"`
	Body    string    `json:"texto"`
}

type mudanzaHistoria struct {
	vigente mudanzaVersionWiki
	older   []mudanzaVersionWiki // la más vieja primero
	fuera   int                  // las que no caben
}

func (h mudanzaHistoria) nombra(marca string) bool {
	return slices.ContainsFunc(h.older, func(v mudanzaVersionWiki) bool { return strings.Contains(v.Body, marca) })
}

func mudanzaHistoriaWiki(z *zip.Reader, slug string) (mudanzaHistoria, error) {
	var h mudanzaHistoria
	if !mudanzaTramo(slug) {
		return h, nil
	}
	lineas, err := mudanzaLineas[mudanzaVersionWiki](z, "wiki/historial/"+slug+".jsonl")
	if err != nil {
		return h, err
	}
	total := 0
	for _, v := range lineas {
		switch {
		case v.Current:
			h.vigente = v
		case !v.Kept || strings.TrimSpace(v.Body) == "":
		case len(h.older) == mudanzaVersionesPagina || total+len(v.Body) > mudanzaHistoriaTope:
			h.fuera++
		default:
			total += len(v.Body)
			h.older = append(h.older, v)
		}
	}
	slices.Reverse(h.older)
	return h, nil
}

// paginaConHistoria crea la página con sus versiones anteriores; cada una dice de cuándo es, porque aquí se apunta con la
// fecha de hoy.
func (m *mudanza) paginaConHistoria(ref, ruta, titulo, cuerpo string, h mudanzaHistoria, nombres *strings.Replacer) {
	que := ref + m.p.tr(": página «") + titulo + "»"
	nota := func(v mudanzaVersionWiki) string {
		s := v.At.Format("2006-01-02")
		if v.Note != "" {
			s += " · " + v.Note
		}
		if r := []rune(s); len(r) > 200 {
			s = string(r[:200])
		}
		return s
	}
	older := []map[string]string{}
	for _, v := range h.older {
		older = append(older, map[string]string{"title": v.Title, "body": nombres.Replace(v.Body), "note": nota(v), "author": v.Author})
	}
	m.paso(que, http.MethodPost, ruta+"/wiki/import-page", map[string]any{"title": titulo, "body": cuerpo,
		"note": nota(h.vigente), "author": h.vigente.Author, "older": older})
	if h.fuera > 0 {
		m.aMano(m.p.tr("%s: entran %d de sus %d versiones anteriores; las demás quedan en el zip."), que, len(h.older), len(h.older)+h.fuera)
	}
}
