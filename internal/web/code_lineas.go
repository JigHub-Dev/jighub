package web

import (
	"bytes"
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/highlight"
	"jighub/internal/jigd"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
)

// `/{org}/{proj}/lineas/@N/ruta?l=3-9`: el trozo de un archivo que se pinta debajo de un enlace permanente a esas líneas escrito
// en un issue o un comentario (web/src/js/lineas.js; docs/diseno/CITAS-DE-CODIGO.md). Lo pide el navegador de quien mira, así
// que valen sus permisos sobre ese proyecto: quien no lo puede leer se queda con el enlace. Solo @N fijos, solo lectura.
// El código nunca se guarda con el texto ni se copia en correos, avisos, webhooks, API o exportaciones: ahí va solo el enlace.
// Las claves que reconocen las reglas salen tapadas.

const (
	quoteLines = 30        // líneas que se enseñan
	quoteFile  = 512 << 10 // un archivo mayor no se cita: queda el enlace
	quoteRunes = 400       // una línea más larga se corta y va sin color
)

var quoteRange = regexp.MustCompile(`^([1-9]\d{0,6})(?:-([1-9]\d{0,6}))?$`)

// carry conserva el título y el texto con los que se llegó («Abrir issue» desde unas líneas) al elegir plantilla.
func (vm IssueNewVM) carry() string {
	q := url.Values{}
	if vm.Title != "" {
		q.Set("titulo", vm.Title)
	}
	if vm.From != "" {
		q.Set("desde", vm.From) // la cita se vuelve a armar: entera no cabe en la dirección
	} else if vm.CopyOf > 0 {
		q.Set("copia", strconv.Itoa(vm.CopyOf))
	} else if vm.Body != "" {
		q.Set("cuerpo", vm.Body)
	}
	if len(q) == 0 {
		return ""
	}
	return "&" + q.Encode()
}

// lineTipOf es conv.TipFunc: el @N con el que se fija un enlace a líneas escrito sin él. Quién puede pedirlo lo decide conv.
func (s *Server) lineTipOf(ctx context.Context, p store.Project, trunk string) (uint64, bool) {
	if s.jd == nil || p.JigdDoubtMs != nil {
		return 0, false
	}
	ctx = jigd.WithTrunk(ctx, trunk) // el de la petición no vale: manda el que dice el enlace
	if trunk != "" {
		t, found, err := s.trunkInfo(ctx, p, trunk)
		return t.Tip, err == nil && found && t.Tip > 0
	}
	st, err := s.loadStatus(ctx, p)
	return st.Tip, err == nil && st.Tip > 0
}

// LineQuoteVM es el dato del trozo citado.
type LineQuoteVM struct {
	Name, Path, Href string
	Ref              string // «@12», o «tronco@12»
	From, To         int    // las que se enseñan
	More             int    // líneas pedidas que no caben
	Rows             []QuoteRow
}

// QuoteRow es una línea citada; HTML ya va escapado.
type QuoteRow struct {
	N    int
	HTML string
}

// Span es «línea 3» o «líneas 3 a 9».
func (vm LineQuoteVM) Span() string {
	if vm.From == vm.To {
		return "línea " + strconv.Itoa(vm.From)
	}
	return "líneas " + strconv.Itoa(vm.From) + " a " + strconv.Itoa(vm.To)
}

// quoteMemory es lo que puede llegar a ocupar citar un archivo de size bytes: el archivo, su copia tapada y el resaltado.
func quoteMemory(size int64) int64 { return capped(size*16 + 64<<10) }

// quoteSpan lee `3` o `3-9`, en cualquier orden.
func quoteSpan(s string) (from, to int, ok bool) {
	m := quoteRange.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	from, _ = strconv.Atoi(m[1])
	to = from
	if m[2] != "" {
		to, _ = strconv.Atoi(m[2])
	}
	return min(from, to), max(from, to), true
}

// quoteRows arma las líneas from a to (ya dentro de raw), con el color de colored si la línea no es demasiado larga.
func quoteRows(raw, colored []string, from, to int) []QuoteRow {
	rows := make([]QuoteRow, 0, to-from+1)
	for n := from; n <= to; n++ {
		line := raw[n-1]
		var out string
		switch {
		case utf8.RuneCountInString(line) > quoteRunes:
			out = html.EscapeString(string([]rune(line)[:quoteRunes])) + "…"
		case n <= len(colored):
			out = colored[n-1]
		default:
			out = html.EscapeString(line)
		}
		rows = append(rows, QuoteRow{N: n, HTML: ocultos.MarkHTML(out)})
	}
	return rows
}

func (s *Server) codeLineQuote(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	from, to, ok := quoteSpan(r.URL.Query().Get("l"))
	rel, err := cleanPath(cr.Rest)
	if !ok || !cr.HasRef || err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	p := ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if cr.Tx > st.Tip {
		s.notFound(w, r)
		return
	}
	info, err := s.catMemo(ctx, p, cr.Tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			s.notFound(w, r)
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	if info.Kind == "dir" || info.Kind == "symlink" || info.Kind == "link" || info.Target != "" || info.Size > quoteFile {
		s.notFound(w, r)
		return
	}
	ctx, release, err := tope.Heavy.Reserve(ctx, quoteMemory(info.Size))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	data, _, err := s.readMemo(ctx, p, cr.Tx, rel, quoteFile, info.Hash, info.Size)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if !utf8.Valid(data) || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		s.notFound(w, r)
		return
	}
	// El mismo corte que la vista del archivo: comparten el resultado del resaltado y no hay líneas que allí no existan.
	if cut := lineCut(data, maxViewLines+1); cut < len(data) {
		data = data[:cut]
	}
	// Se tapa sobre el archivo entero (una clave PEM ocupa varias líneas) y sin cambiar el número de líneas.
	text := highlight.Normalize(data)
	masked, ok := claves.RedactFile(text)
	if !ok {
		s.notFound(w, r)
		return
	}
	hash := info.Hash
	if masked != text {
		data, hash = []byte(masked+"\n"), hash+":tapado"
	}
	raw := strings.Split(masked, "\n")
	if from > len(raw) {
		s.notFound(w, r)
		return
	}
	to = min(to, len(raw))
	shown := min(to, from+quoteLines-1)
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: cr.Tx}
	anchor := "#L" + strconv.Itoa(from)
	if to != from {
		anchor += "-L" + strconv.Itoa(to)
	}
	vm := LineQuoteVM{Name: ui.FullName(ref.Org.Slug, p.Slug), Path: rel, Href: l.PermaFile(rel) + anchor,
		Ref: refSeg(ref.Trunk, cr.Tx), From: from, To: shown, More: to - shown,
		Rows: quoteRows(raw, s.highlighted(ctx, hash, rel, data).Lines, from, shown)}
	w.Header().Set("Cache-Control", "private, no-store") // lo resuelve cada lector, con sus permisos de ahora
	s.render(w, r, http.StatusOK, lineQuote(vm))
}
