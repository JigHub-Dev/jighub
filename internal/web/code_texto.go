package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/histtexto"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// `/{org}/{proj}/quien-puso/[@N]?q=texto&ruta=carpeta`: en qué cambios se añadió o se quitó un texto
// (docs/diseno/QUIEN-PUSO-UN-TEXTO.md). Solo lectura, con los permisos de ver el código; las claves reconocidas salen tapadas.

// textHistoryMemory: las páginas de diff que se van mirando, de una en una, y lo que se guarda de ellas.
const textHistoryMemory = 32 << 20

// TextHistoryVM es el dato de la búsqueda de un texto en la historia.
type TextHistoryVM struct {
	Page
	L        codeLinks
	Q, Path  string
	Regex    bool // Q es una expresión regular
	Agent    string
	Since    string // AAAA-MM-DD, como se escribió
	Until    string
	Hits     []TextHitRow
	Ran      bool // hubo recorrido
	Looked   int
	Note     string // por qué se dejó de mirar
	Next     string // dirección para seguir con lo anterior
	Unread   []uint64
	MoreSkip int
	Ask      string // por qué no hay recorrido
}

// TextHitRow es un cambio que añadió, quitó o movió el texto.
type TextHitRow struct {
	histtexto.Hit
	Motive string
	State  TxState
}

func textHitMotive(r *TextHitRow) *string { return &r.Motive }

func textHitPill(k histtexto.Kind) (string, string) {
	switch k {
	case histtexto.Added:
		return "ok", "Lo añadió"
	case histtexto.Removed:
		return "alerta", "Lo quitó"
	}
	return "info", "Lo movió"
}

// TextHistory es la dirección de la búsqueda de un texto en la historia desde este @N.
func (l codeLinks) TextHistory(q, ruta string) string {
	h := l.Base + "/quien-puso"
	if s := l.seg(); s != "" {
		h += "/" + s
	}
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if ruta != "" {
		v.Set("ruta", ruta)
	}
	if len(v) > 0 {
		h += "?" + v.Encode()
	}
	return h
}

// lineValue y blockValue son lo que se escribe en cada cuadro: uno de una línea no puede llevar saltos.
func (vm TextHistoryVM) lineValue() string {
	if histtexto.MultiLine(vm.Q) {
		return ""
	}
	return vm.Q
}

func (vm TextHistoryVM) blockValue() string {
	if histtexto.MultiLine(vm.Q) {
		return vm.Q
	}
	return ""
}

// action es adonde va el formulario: la misma dirección sin consulta (un formulario GET la reemplaza).
func (vm TextHistoryVM) action() string { return vm.L.TextHistory("", "") }

func textHitLineNumber(kind byte, old, new int) string {
	if kind == '-' {
		return lineNumber(old)
	}
	return lineNumber(new)
}

func (s *Server) codeTextHistory(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	query := r.URL.Query()
	raw := cr.Rest
	if query.Has("ruta") {
		raw = query.Get("ruta")
	}
	rel, err := cleanPath(strings.Trim(strings.TrimSpace(raw), "/"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Buscar un texto en la historia")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, cr.Tx, cr.HasRef)
	if !ok {
		return
	}
	p := ref.Project
	vm := TextHistoryVM{Page: pg, L: codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}, Q: query.Get("q"), Path: rel, Regex: query.Get("re") == "1",
		Agent: strings.TrimSpace(query.Get("agente")), Since: query.Get("desde"), Until: query.Get("hasta")}
	if block := query.Get("bloque"); strings.TrimSpace(block) != "" { // el cuadro de varias líneas manda sobre el de una
		vm.Q = strings.ReplaceAll(block, "\r\n", "\n")
	}
	vm.Title = "Quién puso o quitó un texto · " + p.Name
	vm.Crumbs = append(vm.Crumbs, Crumb{Label: "historia", Href: vm.L.History(rel)}, Crumb{Label: "buscar un texto"})
	ask := func(status int, why string) {
		vm.Ask = why
		s.render(w, r, status, textHistoryPage(vm))
	}
	if vm.Q == "" {
		ask(http.StatusOK, "Escribe un texto para ver en qué cambios apareció y en cuáles desapareció.")
		return
	}
	if err := histtexto.Check(vm.Q); err != nil {
		ask(http.StatusBadRequest, "Escribe de 3 caracteres a 200 bytes en una línea, o un bloque de hasta 40 líneas y 2000 bytes con alguna de 3 caracteres o más.")
		return
	}
	var since, until time.Time
	if vm.Since != "" {
		if since, err = time.Parse(time.DateOnly, vm.Since); err != nil {
			ask(http.StatusBadRequest, "«Desde» es una fecha AAAA-MM-DD.")
			return
		}
	}
	if vm.Until != "" {
		if until, err = time.Parse(time.DateOnly, vm.Until); err != nil {
			ask(http.StatusBadRequest, "«Hasta» es una fecha AAAA-MM-DD.")
			return
		}
		until = until.AddDate(0, 0, 1)
	}
	var re *regexp.Regexp
	if vm.Regex {
		if re, err = histtexto.Regex(ctx, vm.Q); err != nil {
			var bad *codesearch.SyntaxError
			switch {
			case errors.As(err, &bad):
				ask(http.StatusBadRequest, strings.TrimSpace(bad.Reason+" "+bad.Hint))
			case errors.Is(err, histtexto.ErrRegexLines):
				ask(http.StatusBadRequest, "La expresión regular se busca línea a línea: escríbela en una sola.")
			case errors.Is(err, histtexto.ErrEmptyMatch):
				ask(http.StatusBadRequest, "La expresión no puede coincidir con el texto vacío.")
			default:
				w.Header().Set("Retry-After", "10")
				s.fail(w, r, http.StatusServiceUnavailable, "Hay demasiadas búsquedas a la vez", "Vuelve a cargar en unos segundos.")
			}
			return
		}
	}
	release, free := histtexto.Gate.Acquire(ctx)
	if !free {
		w.Header().Set("Retry-After", "10")
		s.fail(w, r, http.StatusServiceUnavailable, "Hay demasiadas búsquedas en la historia a la vez", "Vuelve a cargar en unos segundos. Cada persona lleva una a la vez.")
		return
	}
	defer release()
	q := histtexto.Query{Text: vm.Q, Path: rel, Tx: rf.Tx, Re: re, Agent: vm.Agent, Since: since, Until: until}
	if rel != "" {
		info, err := s.catMemo(ctx, p, rf.Tx, rel)
		switch {
		case err == nil:
			q.File = info.Kind != "dir"
		case !jigd.IsNotFound(err): // lo que ya no está se busca igual: es lo normal cuando algo se quitó
			s.jigdFail(w, r, err)
			return
		}
	}
	res, err := histtexto.Walk(ctx, s.jd, p.JigdProject, q)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Ran, vm.Looked, vm.Note, vm.Unread, vm.MoreSkip = true, res.Looked, res.Why(), res.Unread, res.UnreadMore
	for _, h := range res.Hits {
		vm.Hits = append(vm.Hits, TextHitRow{Hit: h, Motive: h.Record.Motive, State: pg.Status.stateOf(h.Record)})
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Hits, textHitMotive)...)
	if res.Stop == histtexto.StopMore {
		vm.Next = codeLinks{Base: vm.L.Base, Trunk: vm.L.Trunk, Tx: res.NextTx}.TextHistory(vm.Q, res.NextPath)
		if vm.Regex {
			vm.Next += "&re=1"
		}
		for k, v := range map[string]string{"agente": vm.Agent, "desde": vm.Since, "hasta": vm.Until} {
			if v != "" {
				vm.Next += "&" + k + "=" + url.QueryEscape(v)
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	vm.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	s.render(w, r, http.StatusOK, textHistoryPage(vm))
}

// unreadText nombra los cambios con algo sin leer.
func unreadText(tx []uint64, more int) string {
	names := make([]string, len(tx))
	for i, t := range tx {
		names[i] = "@" + strconv.FormatUint(t, 10)
	}
	out := strings.Join(names, ", ")
	if more > 0 {
		out += " y " + plural(more, "cambio más", "cambios más")
	}
	return out
}
