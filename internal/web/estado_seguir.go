package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// Seguir el estado del servicio: el canal Atom de incidentes y el aviso por correo (internal/estado/seguir.go). El correo lo pide
// cualquiera sin cuenta, así que la petición tiene topes por conexión, por dirección y globales, y contesta lo mismo esté o no
// apuntada la dirección. Los GET de los enlaces preguntan y los POST aplican: los filtros de correo abren los enlaces antes que
// la persona.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		h := statusFollowHandlers{s: s, board: estado.New(s.pool, estado.Probes{}, s.cfg.Mode == config.ModeCloud), byIP: newLimiter(vbase.StatusAsksPerIP, time.Hour)}
		g.HandleFunc("GET "+vbase.StatusFeedPath, h.feed)
		g.HandleFunc("POST "+vbase.StatusMailPath, h.ask)
		g.HandleFunc("GET "+vbase.StatusConfirmPath, h.confirmForm)
		g.HandleFunc("POST "+vbase.StatusConfirmPath, h.confirm)
		g.HandleFunc("GET "+vbase.StatusUnsubPath, h.unsubscribeForm)
		g.HandleFunc("POST "+vbase.StatusUnsubPath, h.unsubscribe)
	})
}

// statusFollowHandlers usa board solo para leer el ajuste y los incidentes: no comprueba las partes.
type statusFollowHandlers struct {
	s     *Server
	board *estado.Board
	byIP  *limiter
}

// statusMail dice si se puede ofrecer el aviso por correo: hay con qué enviar y con qué firmar la baja.
func (s *Server) statusMail() bool { return s.vivo.Mail && len(s.unsubKey) > 0 }

// published dice si la página está publicada; si no, o con withMail y sin correo saliente, ya respondió.
func (h statusFollowHandlers) published(w http.ResponseWriter, r *http.Request, withMail bool) bool {
	public, err := h.board.Public(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	if !public || withMail && !h.s.statusMail() {
		h.s.notFound(w, r)
		return false
	}
	return true
}

func (h statusFollowHandlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	h.s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEstadoSinAtender.T(r.Context()), err.Error())
}

func (h statusFollowHandlers) note(w http.ResponseWriter, r *http.Request, code int, title, text string) {
	h.s.render(w, r, code, vbase.StatusMailNotePage(title, text))
}

func (h statusFollowHandlers) busy(w http.ResponseWriter, r *http.Request) {
	tope.SetRetryAfter(w.Header(), time.Hour)
	h.note(w, r, http.StatusTooManyRequests, textos.EnjambreAgentesEstadoDemasiadas.T(r.Context()), textos.EnjambreAgentesEstadoLuego.T(r.Context()))
}

func (h statusFollowHandlers) ask(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !h.published(w, r, true) || !h.s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	email, err := auth.NormalizeEmail(r.PostFormValue("correo"))
	if err != nil {
		h.note(w, r, http.StatusUnprocessableEntity, textos.EnjambreAgentesEstadoDireccionMal.T(r.Context()), textos.EnjambreAgentesEstadoRevisala.T(r.Context()))
		return
	}
	if !h.byIP.allow(clientIP(r)) {
		h.busy(w, r)
		return
	}
	sum := sha256.Sum256([]byte(email))
	address := "estado:correo:dir:" + hex.EncodeToString(sum[:16])
	mine, err := h.s.q.HitThrottle(ctx, store.HitThrottleParams{Key: address, WindowSeconds: (24 * time.Hour).Seconds()})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Una dirección en su tope se contesta como las demás y no gasta del tope de todas.
	if mine.Hits <= vbase.StatusAsksPerAddress {
		all, err := h.s.q.HitThrottle(ctx, store.HitThrottleParams{Key: "estado:correo:todas", WindowSeconds: time.Hour.Seconds()})
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if all.Hits > vbase.StatusAsksPerHour {
			if err := h.s.q.ReturnThrottle(ctx, address); err != nil {
				h.s.logErr(r, err)
			}
			h.busy(w, r)
			return
		}
		if err := estado.Request(ctx, h.s.pool, email); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	h.note(w, r, http.StatusOK, textos.EnjambreAgentesEstadoRevisaCorreo.T(r.Context()), textos.EnjambreAgentesEstadoSiNoEstaba.T(r.Context()))
}

func (h statusFollowHandlers) badLink(w http.ResponseWriter, r *http.Request) {
	h.s.fail(w, r, http.StatusNotFound, textos.EnjambreAgentesEstadoEnlaceMal.T(r.Context()), textos.EnjambreAgentesEstadoEnlaceMalPorQue.T(r.Context()))
}

func (h statusFollowHandlers) confirmForm(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !h.published(w, r, true) {
		return
	}
	token := r.URL.Query().Get("t")
	ok, err := estado.ValidLink(r.Context(), h.s.pool, token)
	switch {
	case err != nil:
		h.fail(w, r, err)
	case !ok:
		h.badLink(w, r)
	default:
		h.s.render(w, r, http.StatusOK, vbase.StatusMailAskPage(textos.EnjambreAgentesEstadoConfirmarTitulo.T(r.Context()), textos.EnjambreAgentesEstadoConfirmarTexto.T(r.Context()),
			vbase.StatusConfirmPath+"?t="+url.QueryEscape(token), textos.ComunConfirmar.T(r.Context())))
	}
}

func (h statusFollowHandlers) confirm(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !h.published(w, r, true) {
		return
	}
	switch err := estado.Confirm(r.Context(), h.s.pool, r.URL.Query().Get("t")); {
	case errors.Is(err, estado.ErrBadLink):
		h.badLink(w, r)
	case errors.Is(err, estado.ErrListFull):
		h.note(w, r, http.StatusConflict, textos.EnjambreAgentesEstadoListaLlena.T(r.Context()), textos.EnjambreAgentesEstadoListaLlenaTexto.T(r.Context()))
	case err != nil:
		h.fail(w, r, err)
	default:
		h.note(w, r, http.StatusOK, textos.EnjambreAgentesEstadoApuntada.T(r.Context()), textos.EnjambreAgentesEstadoApuntadaTexto.T(r.Context()))
	}
}

// La baja vale aunque la página esté retirada o el correo apagado: solo borra.
func (h statusFollowHandlers) unsubscribeForm(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	token := r.URL.Query().Get("t")
	if _, ok := estado.ParseUnsubscribeToken(h.s.unsubKey, token); !ok {
		h.badLink(w, r)
		return
	}
	h.s.render(w, r, http.StatusOK, vbase.StatusMailAskPage(textos.EnjambreAgentesEstadoBajaTitulo.T(r.Context()), textos.EnjambreAgentesEstadoBajaTexto.T(r.Context()),
		vbase.StatusUnsubPath+"?t="+url.QueryEscape(token), textos.EnjambreAgentesEstadoDarmeBaja.T(r.Context())))
}

func (h statusFollowHandlers) unsubscribe(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id, ok := estado.ParseUnsubscribeToken(h.s.unsubKey, r.URL.Query().Get("t"))
	if !ok {
		h.badLink(w, r)
		return
	}
	if err := estado.Unsubscribe(r.Context(), h.s.pool, id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.note(w, r, http.StatusOK, textos.EnjambreAgentesEstadoBajaHecha.T(r.Context()), textos.EnjambreAgentesEstadoBajaHechaTexto.T(r.Context()))
}

// feed es el canal Atom: una entrada por cada texto publicado, lo mismo que enseña la página y sin quién lo escribió.
func (h statusFollowHandlers) feed(w http.ResponseWriter, r *http.Request) {
	if !h.published(w, r, false) {
		return
	}
	open, past, err := h.board.Incidents(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	site := strings.TrimRight(h.s.cfg.BaseURL, "/")
	page, self := site+vbase.StatusPath, site+vbase.StatusFeedPath
	type item struct {
		At time.Time `json:"-"`
		e  atomEntry
	}
	var items []item
	ctx := r.Context()
	for _, in := range slices.Concat(open, past) {
		summary := textos.EnjambreAgentesEstadoIncidenteAbierto.T(ctx)
		if !in.Closed.IsZero() {
			summary = textos.EnjambreAgentesEstadoIncidenteCerrado.T(ctx)
		}
		if in.Part != "" {
			summary += ". " + textos.EnjambreAgentesEstadoParte.T(ctx, estado.PartName(in.Part))
		}
		for _, u := range in.Updates {
			id := page + "#" + in.ID.String() + "-" + strconv.FormatInt(u.At.UnixMicro(), 10)
			items = append(items, item{u.At, atomEntry{ID: id, Title: in.Title, Updated: atomTime(u.At), Published: atomTime(u.At), Author: atomName{Name: "jighub"},
				Link: atomLink{Rel: "alternate", Type: "text/html", Href: page}, Summary: summary, Content: atomText{Type: "text", Body: u.Body}}})
		}
	}
	slices.SortStableFunc(items, func(a, b item) int { return b.At.Compare(a.At) })
	feed := atomFeed{Lang: string(idioma.Actual(ctx)), ID: self, Title: textos.EnjambreAgentesEstadoFeedTitulo.T(ctx), Subtitle: textos.EnjambreAgentesEstadoFeedSubtitulo.T(ctx),
		Links: []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: page}}}
	newest := time.Unix(0, 0)
	for _, it := range items[:min(len(items), atomEntries)] {
		if it.At.After(newest) {
			newest = it.At
		}
		feed.Entries = append(feed.Entries, it.e)
	}
	feed.Updated = atomTime(newest)

	hd := w.Header()
	hd.Set("Content-Type", "application/atom+xml; charset=utf-8")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "public, max-age=300")
	hd.Add("Vary", "Accept-Language, Cookie")
	hd.Set("Last-Modified", newest.UTC().Truncate(time.Second).Format(http.TimeFormat))
	_, _ = w.Write([]byte(xml.Header))
	taparFeed(&feed)
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(feed)
}
