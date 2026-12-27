package api

// Las sugerencias a la wiki por la API (internal/wiki/sugerencias.go). Quién puede qué lo decide el servicio, el mismo de la web.
//
//	GET    …/wiki/suggestions?state=          las que quien pide puede ver
//	POST   …/wiki/suggestions                 sugiere un cambio (`page`, `base_rev`) o una página nueva
//	GET    …/wiki/suggestions/{number}        una, con su texto y la diferencia con lo que hay
//	POST   …/wiki/suggestions/{number}/accept la guarda como versión nueva, firmada por quien sugirió
//	POST   …/wiki/suggestions/{number}/reject la cierra con un motivo
//	DELETE …/wiki/suggestions/{number}        borra su texto; lo hace una persona

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/md"
	"jighub/internal/udiff"
	"jighub/internal/wiki"
)

const wikiSuggestionsPath = wikiPath + "/suggestions"

type wikiSuggestionJSON struct {
	Number      int        `json:"number"`
	New         bool       `json:"new"`            // propone una página nueva
	Page        string     `json:"page,omitempty"` // dirección de la página
	PageTitle   string     `json:"page_title,omitempty"`
	Title       string     `json:"title,omitempty"` // el título que propone
	Note        string     `json:"note,omitempty"`
	By          string     `json:"by"`
	ByKind      string     `json:"by_kind"`
	State       string     `json:"state"` // abierta | aceptada | rechazada | retirada
	Reason      string     `json:"reason,omitempty"`
	DecidedBy   string     `json:"decided_by,omitempty"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	AcceptedRev int        `json:"accepted_rev,omitempty"`
	BaseRev     int        `json:"base_rev"` // versión que vio quien sugirió
	Rev         int        `json:"rev"`      // versión vigente: la que se manda en `base_rev` al aceptar
	Stale       bool       `json:"stale,omitempty"`
	Gone        bool       `json:"gone,omitempty"`     // la página se borró
	Withheld    bool       `json:"withheld,omitempty"` // oculta o borrada: no se da su texto
	Mine        bool       `json:"mine,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	URL         string     `json:"url"`
}

type wikiSuggestionDocJSON struct {
	wikiSuggestionJSON
	Body    string `json:"body,omitempty"`
	Diff    string `json:"diff,omitempty"` // de la página de ahora al texto sugerido
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	// HiddenText: el título, el motivo o el texto llevan algo que la web no enseña.
	HiddenText bool `json:"hidden_text,omitempty"`
}

type wikiSuggestIn struct {
	Page    string `json:"page,omitempty"` // vacía: página nueva
	BaseRev int    `json:"base_rev,omitempty"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body"`
	Note    string `json:"note,omitempty"`
}

type wikiSuggestionSentJSON struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type wikiAcceptIn struct {
	BaseRev   int  `json:"base_rev,omitempty"`
	Overwrite bool `json:"overwrite,omitempty"` // confirma reemplazar lo que cambió después de la sugerencia
}

type wikiAcceptedJSON struct {
	Page string `json:"page"`
	URL  string `json:"url"`
}

type wikiRejectIn struct {
	Reason string `json:"reason"`
}

func init() {
	b := wikiSuggestionsPath
	for k, v := range map[string]opDoc{
		"GET " + b: {Tag: tWiki, Summary: "Sugerencias a la wiki", Perm: authz.ProjectRead, List: true, Resp: wikiSuggestionJSON{},
			Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "abierta, aceptada, rechazada o retirada; sin él, todas."}),
			Desc:  "Quien mantiene las ve todas; el resto, las suyas. Las abiertas primero."},
		"POST " + b: {Tag: tWiki, Summary: "Sugerir un cambio en la wiki", Perm: authz.ProjectComment, Body: wikiSuggestIn{}, Resp: wikiSuggestionSentJSON{}, Status: 201,
			Desc: "Para quien lee la wiki y no puede editarla, si el proyecto lo admite. Sin `page` propone una página nueva; con ella, `base_rev` es la versión leída. Nada se publica hasta que lo acepten."},
		"GET " + b + "/{number}": {Tag: tWiki, Summary: "Una sugerencia a la wiki", Perm: authz.ProjectRead, Resp: wikiSuggestionDocJSON{},
			Desc: "Con su texto y la diferencia con la página de ahora. La ven quien la escribió y quien mantiene."},
		"POST " + b + "/{number}/accept": {Tag: tWiki, Summary: "Aceptar una sugerencia", Perm: authz.ProjectLand, Body: wikiAcceptIn{}, Resp: wikiAcceptedJSON{},
			Desc: "Para quien mantiene. Queda como versión nueva firmada por quien sugirió. `base_rev` es la versión vigente (`rev`); si la página cambió desde la sugerencia, además `overwrite`."},
		"POST " + b + "/{number}/reject": {Tag: tWiki, Summary: "Rechazar una sugerencia", Perm: authz.ProjectLand, Body: wikiRejectIn{}, NoContent: true,
			Desc: "Para quien mantiene, con `reason`."},
		"DELETE " + b + "/{number}": {Tag: tWiki, Summary: "Retirar una sugerencia", Perm: authz.ProjectComment, NoContent: true,
			Desc: "Borra su texto y no vuelve: quien la escribió, o quien mantiene si ya está rechazada. Lo hace una persona. A un agente, 403 `people_only`."},
	} {
		docs[k] = v
	}
}

func (a *API) registerWikiSuggestions() {
	a.handle("GET "+wikiSuggestionsPath, a.need(a.wikiSuggestionList))
	a.handle("POST "+wikiSuggestionsPath, a.need(a.wikiSuggest))
	a.handle("GET "+wikiSuggestionsPath+"/{number}", a.need(a.wikiSuggestionGet))
	a.handle("POST "+wikiSuggestionsPath+"/{number}/accept", a.need(a.wikiSuggestionAccept))
	a.handle("POST "+wikiSuggestionsPath+"/{number}/reject", a.need(a.wikiSuggestionReject))
	a.handle("DELETE "+wikiSuggestionsPath+"/{number}", a.need(a.wikiSuggestionWithdraw))
}

func (a *API) wikiSuggestionView(wc wikiCtx, v wiki.Suggestion) wikiSuggestionJSON {
	return wikiSuggestionJSON{Number: int(v.Number), New: v.New, Page: v.Slug, PageTitle: v.PageTitle, Title: v.Title, Note: v.Note, By: v.By, ByKind: v.ByKind,
		State: v.State, Reason: v.Reason, DecidedBy: v.DecidedBy, DecidedAt: v.DecidedAt, AcceptedRev: int(v.AcceptedRev), BaseRev: int(v.BaseRev), Rev: int(v.Rev),
		Stale: v.Stale, Gone: v.Gone, Withheld: v.Withheld, Mine: v.Mine, CreatedAt: v.At,
		URL: a.webURL(wc.base + "/wiki/-/sugerencias/" + strconv.Itoa(int(v.Number)))}
}

// wikiSuggestionNumber lee el número de la ruta. Con falso ya contestó.
func (a *API) wikiSuggestionNumber(w http.ResponseWriter, r *http.Request) (int32, bool) {
	n := wikiRevNumber(r.PathValue("number"))
	if n == 0 {
		a.failWiki(w, wiki.ErrNoSuggestion)
		return 0, false
	}
	return n, true
}

func (a *API) wikiSuggestionList(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "", wiki.SuggestionOpen, wiki.SuggestionAccepted, wiki.SuggestionRejected, wiki.SuggestionWithdrawn:
	default:
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "state", []string{wiki.SuggestionOpen, wiki.SuggestionAccepted, wiki.SuggestionRejected, wiki.SuggestionWithdrawn})
		return
	}
	list, err := a.wiki.Suggestions(r.Context(), wc.p, who, state)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiSuggestionJSON, 0, len(list))
	for _, v := range list {
		out = append(out, a.wikiSuggestionView(wc, v))
	}
	if pg, good := paginate(w, r, out, func(v wikiSuggestionJSON) string { return strconv.Itoa(v.Number) }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) wikiSuggestionGet(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	n, good := a.wikiSuggestionNumber(w, r)
	if !good {
		return
	}
	v, err := a.wiki.Suggestion(r.Context(), wc.p, who, n)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := wikiSuggestionDocJSON{wikiSuggestionJSON: a.wikiSuggestionView(wc, v), Body: v.Body}
	if v.Body != "" {
		d := udiff.Make(r.Context(), wiki.DiffText(v.Current), wiki.DiffText(v.Body))
		if d.Busy {
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas comparaciones a la vez. Vuelve a pedirla en unos segundos.")
			return
		}
		_, hidden := md.CopyableText(d.Text)
		out.Diff, out.Added, out.Removed = d.Text, d.Added, d.Removed
		out.HiddenText = hidden || wikiHidden(r, v.Body, v.Title, v.Note)
	}
	okDiff(w, out)
}

func (a *API) wikiSuggest(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return
	}
	var in wikiSuggestIn
	if !readWiki(w, r, &in) {
		return
	}
	// Ya recibido todo: el token, el proyecto y los bloqueos se vuelven a leer.
	c, p, good := a.stillMay(w, r, c, wc.p, authz.ProjectComment)
	if !good {
		return
	}
	wc.p = p
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	if in.BaseRev < 0 || in.BaseRev > math.MaxInt32 || in.Page != "" && in.BaseRev == 0 {
		fail(w, http.StatusUnprocessableEntity, "base_required", "Di en `base_rev` la versión (`rev`) de la que partiste.")
		return
	}
	n, err := a.wiki.Suggest(r.Context(), wc.p, who, in.Page, int32(in.BaseRev), wiki.Draft{Title: in.Title, Body: in.Body, Note: in.Note})
	if err != nil {
		a.failWiki(w, err)
		return
	}
	created(w, wikiSuggestionSentJSON{Number: int(n), URL: a.webURL(wc.base + "/wiki/-/sugerencias/" + strconv.Itoa(int(n)))})
}

func (a *API) wikiSuggestionAccept(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	n, good := a.wikiSuggestionNumber(w, r)
	if !good {
		return
	}
	var in wikiAcceptIn
	if !readWiki(w, r, &in) {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	if in.BaseRev < 0 || in.BaseRev > math.MaxInt32 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`base_rev` es el número de la versión vigente.")
		return
	}
	slug, err := a.wiki.Accept(r.Context(), wc.p, who, n, int32(in.BaseRev), in.Overwrite)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	ok(w, wikiAcceptedJSON{Page: slug, URL: a.webURL(wc.base + "/wiki/" + slug)})
}

func (a *API) wikiSuggestionReject(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	n, good := a.wikiSuggestionNumber(w, r)
	if !good {
		return
	}
	var in wikiRejectIn
	if !readWiki(w, r, &in) {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	if err := a.wiki.Reject(r.Context(), wc.p, who, n, in.Reason); err != nil {
		a.failWiki(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) wikiSuggestionWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	// El texto se borra sin vuelta: es de personas, también para lo que sugirió un agente.
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar el texto de una sugerencia no se deshace y lo hace una persona. Un agente puede pedírselo a quien responde por él.")
		return
	}
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	n, good := a.wikiSuggestionNumber(w, r)
	if !good {
		return
	}
	if err := a.wiki.Withdraw(r.Context(), wc.p, who, n); err != nil {
		a.failWiki(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
