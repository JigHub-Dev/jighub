package web

// El host de los sitios web de los proyectos (docs/diseno/SITIOS.md). Sirve páginas escritas por cualquiera, así que va aparte
// de todo lo demás: se desvía antes de sesiones, CSRF y rutas de jighub, solo admite GET y HEAD, no lee ni pone las cookies de
// jighub y no alcanza ninguna de sus rutas.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/sites"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

const (
	// Las dos cookies del dominio de sitios. «__Host-»: solo de ese host, sin que otro sitio pueda pisarlas.
	siteCookie      = "__Host-jighub-sitio"      // abre un sitio que no es público
	siteNonceCookie = "__Host-jighub-sitio-paso" // el secreto del navegador: sin él no se canjea el pase (sites/pase.go)

	siteEnterPath = "/.jighub/entrar"      // del host del sitio: cambia el pase por la cookie
	siteOpenPath  = "/ajustes/abrir-sitio" // de jighub: entrega el pase

	siteRequestsPerIP   = 600 // por minuto
	siteRequestsPerSite = 3000
	siteBytesPerIP      = 1 << 30 // por hora
	siteBytesPerSite    = 5 << 30
)

// siteHost es lo que hace falta para servir sitios; nil sin JIGHUB_SITES_DOMAIN.
type siteHost struct {
	domain             string
	signer             sites.Signer
	perIP, perSite     *windowLimiter
	bytesIP, bytesSite *sites.Budget
}

// cookiesWork dice si el navegador guardará las cookies «Secure» de un sitio: con HTTPS, o en *.localhost. Sin ellas un
// sitio que no es público no se puede abrir.
func (h *siteHost) cookiesWork(secure bool) bool {
	host := h.domain
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return secure || strings.HasSuffix(host, ".localhost")
}

func newSiteHost(domain string, master []byte) *siteHost {
	if domain == "" {
		return nil
	}
	return &siteHost{
		domain: domain, signer: sites.NewSigner(master),
		perIP:     newWindowLimiter(siteRequestsPerIP, time.Minute),
		perSite:   newWindowLimiter(siteRequestsPerSite, time.Minute),
		bytesIP:   sites.NewBudget(siteBytesPerIP, time.Hour),
		bytesSite: sites.NewBudget(siteBytesPerSite, time.Hour),
	}
}

type siteLabelKey struct{}

// sitesFirst manda al servidor de sitios lo que llega a un host de su dominio; lo demás sigue hacia jighub.
func (s *Server) sitesFirst(next http.Handler) http.Handler {
	if s.sites == nil {
		return next
	}
	site := compress(http.HandlerFunc(s.serveSite))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		label, ours := sites.HostLabel(r.Host, s.sites.domain)
		if !ours {
			next.ServeHTTP(w, r)
			return
		}
		site.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), siteLabelKey{}, label)))
	})
}

// siteURL es la dirección del sitio de una etiqueta de host.
func (s *Server) siteURL(label string) string {
	scheme := "http://"
	if strings.HasPrefix(s.cfg.BaseURL, "https://") {
		scheme = "https://"
	}
	return scheme + label + "." + s.sites.domain
}

// siteTarget es el sitio que pide un host.
type siteTarget struct {
	row     store.ProjectSite
	ref     vbase.ProjectRef
	Preview uint64 `json:"-"` // la vista previa de un @N; 0, lo publicado
}

// resolveSite lee el sitio de un host. false: no hay nada que servir (no existe, apagado o retirado).
func (s *Server) resolveSite(ctx context.Context, host string) (siteTarget, bool, error) {
	var none siteTarget
	label, preview := sites.SplitPreview(host)
	all := rls.Maintenance(ctx, "sitios: el host dice qué proyecto es antes de saber su organización") // idioma: no
	row, err := s.q.GetProjectSiteByLabel(all, label)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return none, false, err
	}
	if !row.Enabled || row.BlockedAt.Valid {
		return none, false, nil
	}
	p, err := s.q.GetProjectByID(all, row.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return none, false, err
	}
	org, err := s.q.GetOrg(all, p.OrgID)
	if err != nil {
		return none, false, err
	}
	if sites.Label(org.Slug, p.Slug, p.ID) != row.Label {
		return none, false, nil
	}
	gone, err := s.siteWithdrawn(rls.WithOrg(ctx, org.ID), p)
	if err != nil || gone {
		return none, false, err
	}
	return siteTarget{row: row, ref: vbase.ProjectRef{Org: org, Project: p}, Preview: preview}, true, nil
}

// siteWithdrawn dice si el proyecto está retirado: desligado o en duda con jig, oculto por moderación o cerrado por una
// suspensión. Su sitio no se sirve aunque siga encendido.
func (s *Server) siteWithdrawn(ctx context.Context, p store.Project) (bool, error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return true, nil
	}
	held, err := s.q.ModerationHoldsProject(ctx, p.ID)
	if err != nil || held {
		return held, err
	}
	return s.q.SiteSuspended(ctx, store.SiteSuspendedParams{OrgID: p.OrgID, ProjectID: p.ID})
}

// siteSessionCtx deja en ctx lo que llevaría una petición web de esa sesión, para preguntar por un proyecto de org. false: esa
// sesión no abre nada de esa organización (nació del SSO de otra).
func (s *Server) siteSessionCtx(ctx context.Context, hash []byte, org uuid.UUID) (context.Context, bool, error) {
	ctx = authz.WithSession(ctx, hash)
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	_, ss, err := s.ssoSession(ctx, hash)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ctx, true, nil
	case err != nil:
		return ctx, false, err
	}
	ss.Open = ss.Open || ss.OrgID == org
	return authz.WithSSOSession(ctx, ss), ss.Open, nil
}

// siteViewer comprueba, para un pase o una cookie ya verificados, que la sesión sigue abierta y que la persona ve el proyecto.
func (s *Server) siteViewer(ctx context.Context, c sites.Claims, p store.Project) (context.Context, bool, error) {
	ctx = rls.WithOrg(ctx, p.OrgID)
	hash, err := s.q.GetSessionTokenHash(ctx, store.GetSessionTokenHashParams{ID: c.Session, UserID: c.User})
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, false, nil
	}
	if err != nil {
		return ctx, false, err
	}
	ctx, open, err := s.siteSessionCtx(ctx, hash, p.OrgID)
	if err != nil || !open {
		return ctx, false, err
	}
	u, err := s.q.GetUser(ctx, c.User)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, false, nil
	}
	if err != nil {
		return ctx, false, err
	}
	if u.DisabledAt.Valid {
		return ctx, false, nil
	}
	if authz.Narrowed(ctx, u.ID) {
		u.IsInstanceAdmin = false
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return authz.ActorOf(u) })
	return ctx, s.canView(ctx, p, &u), nil
}

// serveSite atiende un host de sitios.
func (s *Server) serveSite(w http.ResponseWriter, r *http.Request) {
	// Aquí no hay cuenta ni cookies de jighub: el idioma lo dice el navegador.
	r = r.WithContext(idioma.ConPeticion(r.Context(), idioma.DelNavegador("", r.Header.Get("Accept-Language"))))
	lang := r.Context()
	host, _ := r.Context().Value(siteLabelKey{}).(string)
	ip := clientIP(r) // clientAddr ya puso en RemoteAddr la del cliente
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	if s.cfg.Secure() {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeBudget))
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.ErrorContext(r.Context(), "pánico al servir un sitio", "host", host, "ruta", r.URL.Path, "error", v, "pila", string(debug.Stack()))
			siteMessage(lang, w, http.StatusInternalServerError, textos.ComunidadPortalSitioRompio.T(lang), textos.ComunidadPortalSitioReintenta.T(lang))
		}
	}()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		siteMessage(lang, w, http.StatusMethodNotAllowed, textos.ComunidadPortalSitioMetodo.T(lang), textos.ComunidadPortalSitioSoloLee.T(lang))
		return
	}
	if ok, retry := s.sites.perIP.allow(ip); !ok {
		siteTooMany(lang, w, retry)
		return
	}
	// Un service worker seguiría sirviendo el sitio en el navegador después de apagado.
	if r.Header.Get("Service-Worker") != "" {
		siteMessage(lang, w, http.StatusForbidden, textos.ComunidadPortalSitioNoAdmitido.T(lang), textos.ComunidadPortalSitioSinWorkers.T(lang))
		return
	}
	if host == "" {
		siteNotFound(lang, w)
		return
	}
	ctx := tope.WithOrigin(r.Context(), ip)
	ctx = authz.WithActor(ctx, func() authz.Actor { return authz.Anonymous() })
	t, found, err := s.resolveSite(ctx, host)
	if err != nil {
		siteUnavailable(w, r, err)
		return
	}
	if !found {
		s.siteClosed(w, r, host)
		return
	}
	if r.URL.Path == siteEnterPath {
		s.siteEnter(w, r.WithContext(ctx), t, host)
		return
	}
	ctx = rls.WithOrg(ctx, t.ref.Org.ID)
	private := !s.canView(ctx, t.ref.Project, nil)
	if private {
		c, err := r.Cookie(siteCookie)
		if err != nil {
			s.siteClosed(w, r, host)
			return
		}
		claims, ok := s.sites.signer.Open(sites.KindCookie, c.Value, time.Now())
		if !ok || claims.Host != host || claims.Project != t.ref.Project.ID {
			s.siteClosed(w, r, host)
			return
		}
		viewer, ok, err := s.siteViewer(ctx, claims, t.ref.Project)
		if err != nil {
			siteUnavailable(w, r, err)
			return
		}
		if !ok {
			s.siteClosed(w, r, host)
			return
		}
		ctx = tope.WithOrigin(viewer, ip)
	}
	// El tope del sitio cuenta lo que ya se va a servir: si contara lo rechazado, un extraño cerraría un sitio privado.
	if ok, retry := s.sites.perSite.allow(t.row.Label); !ok {
		siteTooMany(ctx, w, retry)
		return
	}
	s.serveSiteFile(w, r.WithContext(ctx), t, private, ip)
}

// siteClosed contesta a lo que no se sirve sin más. Privado, apagado, retirado o que no existe responden igual: quien navega
// pasa por jighub, que solo da el pase a quien ve el proyecto, y se lleva el secreto con el que canjearlo. La ruta de canje
// contesta lo mismo que un pase que no vale, exista o no el sitio.
func (s *Server) siteClosed(w http.ResponseWriter, r *http.Request, host string) {
	if r.URL.Path == siteEnterPath {
		siteEnterRefused(r.Context(), w)
		return
	}
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		// El que ya tiene se conserva: dos pestañas a la vez no se pisan.
		nonce := siteNonce(r)
		if !sites.ValidToken(nonce) {
			nonce = sites.NewNonce()
		}
		http.SetCookie(w, &http.Cookie{Name: siteNonceCookie, Value: nonce, Path: "/", MaxAge: int(sites.NonceTTL / time.Second),
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		to := strings.TrimRight(s.cfg.BaseURL, "/") + siteOpenPath + "?" +
			url.Values{"sitio": {host}, "a": {r.URL.RequestURI()}, "n": {sites.Challenge(nonce)}}.Encode()
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	siteNotFound(r.Context(), w)
}

// siteNonce es el secreto que trae el navegador; vacío si no trae.
func siteNonce(r *http.Request) string {
	c, err := r.Cookie(siteNonceCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func siteEnterRefused(ctx context.Context, w http.ResponseWriter) {
	siteMessage(ctx, w, http.StatusForbidden, textos.ComunidadPortalSitioNoSeAbrio.T(ctx), textos.ComunidadPortalSitioPaseCaducado.T(ctx))
}

// siteEnter cambia un pase por la cookie de este host, solo en el navegador que lo pidió: ni quien lo capture lo canjea, ni se
// puede dejar a otra persona con una sesión ajena mandándole el enlace.
func (s *Server) siteEnter(w http.ResponseWriter, r *http.Request, t siteTarget, host string) {
	q := r.URL.Query()
	claims, ok := s.sites.signer.Open(sites.KindPass, q.Get("pase"), time.Now())
	ok = ok && claims.Host == host && claims.Project == t.ref.Project.ID && claims.BoundTo(siteNonce(r))
	if ok {
		var err error
		if _, ok, err = s.siteViewer(r.Context(), claims, t.ref.Project); err != nil {
			siteUnavailable(w, r, err)
			return
		}
	}
	if !ok {
		siteEnterRefused(r.Context(), w)
		return
	}
	claims.Browser = ""
	claims.Expires = time.Now().Add(sites.CookieTTL)
	http.SetCookie(w, &http.Cookie{Name: siteCookie, Value: s.sites.signer.Seal(sites.KindCookie, claims), Path: "/",
		MaxAge: int(sites.CookieTTL / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	back := q.Get("a")
	if !sites.LocalPath(back) || strings.HasPrefix(back, siteEnterPath) {
		back = "/"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// serveSiteFile sirve el archivo que pide la ruta, en el @N que toca. La petición ya está autorizada.
func (s *Server) serveSiteFile(w http.ResponseWriter, r *http.Request, t siteTarget, private bool, ip string) {
	ctx := r.Context()
	h := w.Header()
	if private {
		// Los sitios del mismo dominio son «same-site» entre sí: sin esto, otro podría incrustar lo de este con su cookie.
		h.Set("Cache-Control", "private, no-store")
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
	} else {
		h.Set("Cache-Control", "public, max-age=60")
	}
	p := t.ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		siteUnavailable(w, r, err)
		return
	}
	tx := t.Preview
	switch {
	case tx > st.Tip:
		siteNotFound(ctx, w)
		return
	case tx == 0 && t.row.Mode == sites.ModeTrunk:
		tx = st.Tip
	case tx == 0:
		tx = st.Green
	}
	if tx == 0 {
		siteMessage(ctx, w, http.StatusNotFound, textos.ComunidadPortalSitioSinPublicar.T(ctx), textos.ComunidadPortalSitioSinCambio.T(ctx))
		return
	}
	file, ok := sites.FilePath(t.row.Folder, r.URL.Path)
	if !ok {
		s.siteMissing(w, r, t, tx, ip)
		return
	}
	info, err := s.catMemo(ctx, p, tx, file)
	switch {
	case siteAbsent(err):
		s.siteMissing(w, r, t, tx, ip)
		return
	case err != nil:
		siteUnavailable(w, r, err)
		return
	case info.Kind == "dir" && !strings.HasSuffix(r.URL.Path, "/"):
		to := r.URL.EscapedPath() + "/"
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusFound)
		return
	case info.Kind != "file": // un enlace simbólico o un submódulo no se siguen
		s.siteMissing(w, r, t, tx, ip)
		return
	case info.Size > sites.MaxFile:
		siteMessage(ctx, w, http.StatusForbidden, textos.ComunidadPortalSitioGrande.T(ctx), textos.ComunidadPortalSitioHasta25.T(ctx))
		return
	}
	h.Set("Content-Type", sites.ContentType(file))
	if info.Hash != "" {
		etag := `"` + info.Hash + `"`
		h.Set("ETag", etag)
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	s.sendSiteFile(w, r, t, tx, file, info.Size, ip, http.StatusOK)
}

// siteAbsent dice si jig contesta que ahí no hay un archivo que dar; también cuando un tramo de la ruta es un archivo.
func siteAbsent(err error) bool {
	var je *jigd.Error
	return jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) || errors.As(err, &je) && je.Code == "InvalidArgument"
}

// siteMissing contesta 404, con el 404.html de la carpeta publicada si lo tiene.
func (s *Server) siteMissing(w http.ResponseWriter, r *http.Request, t siteTarget, tx uint64, ip string) {
	file := path.Join(t.row.Folder, "404.html")
	info, err := s.catMemo(r.Context(), t.ref.Project, tx, file)
	if err != nil || info.Kind != "file" || info.Size > sites.MaxFile {
		siteNotFound(r.Context(), w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.sendSiteFile(w, r, t, tx, file, info.Size, ip, http.StatusNotFound)
}

// sendSiteFile manda el archivo dentro de los topes de tráfico y de memoria.
func (s *Server) sendSiteFile(w http.ResponseWriter, r *http.Request, t siteTarget, tx uint64, file string, size int64, ip string, status int) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(status)
		return
	}
	ipDone, retry, ok := s.sites.bytesIP.Reserve(tope.OriginKey(ip), size)
	if !ok {
		siteTooMany(r.Context(), w, retry)
		return
	}
	siteDone, retry, ok := s.sites.bytesSite.Reserve(t.row.Label, size)
	if !ok {
		ipDone(0)
		siteTooMany(r.Context(), w, retry)
		return
	}
	out := &siteWriter{ResponseWriter: w, send: tope.NewSender(w, false)}
	defer func() {
		ipDone(out.N)
		siteDone(out.N)
	}()
	f, _, release, err := s.openRaw(r.Context(), r, t.ref.Project, tx, file, status == http.StatusOK)
	if err != nil {
		siteUnavailable(w, r, err)
		return
	}
	defer release()
	defer f.Close()
	if status == http.StatusOK {
		serveRaw(out, r, "", f)
		return
	}
	out.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	out.WriteHeader(status)
	if _, err := io.Copy(out, f); err != nil {
		panic(http.ErrAbortHandler) // cortar: lo mandado a medias no puede pasar por entero
	}
}

// siteWriter cuenta lo que sale y corta a quien lee a gotas, para que no retenga la memoria apartada.
type siteWriter struct {
	http.ResponseWriter
	send *tope.Sender
	N    int64 `json:"-"`
}

func (w *siteWriter) Write(b []byte) (int, error) {
	n, err := w.send.Write(b)
	w.N += int64(n)
	return n, err
}

func (w *siteWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// siteMessage es la página propia del host de sitios: sin nada de jighub, ni estilos ni guiones de fuera.
func siteMessage(ctx context.Context, w http.ResponseWriter, code int, title, text string) {
	h := w.Header()
	h.Del("ETag")
	h.Del("Content-Length")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="%[3]s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="light dark"><title>%[1]s</title></head><body style="font-family:system-ui,sans-serif;max-width:34rem;margin:15vh auto;padding:0 1.25rem;line-height:1.5"><main><h1 style="font-size:1.375rem">%[1]s</h1><p>%[2]s</p></main></body></html>`,
		html.EscapeString(title), html.EscapeString(text), idioma.Actual(ctx))
}

func siteNotFound(ctx context.Context, w http.ResponseWriter) {
	siteMessage(ctx, w, http.StatusNotFound, textos.ComunidadPortalSitioNada.T(ctx), textos.ComunidadPortalSitioRevisa.T(ctx))
}

func siteTooMany(ctx context.Context, w http.ResponseWriter, retry time.Duration) {
	tope.SetRetryAfter(w.Header(), retry)
	siteMessage(ctx, w, http.StatusTooManyRequests, textos.ComunidadPortalSitioTrafico.T(ctx), textos.ComunidadPortalSitioTope.T(ctx))
}

func siteUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	var mem *tope.MemoryError
	if errors.As(err, &mem) {
		mem.SetHeader(w.Header())
		siteMessage(r.Context(), w, mem.Status(), textos.ComunidadPortalSitioOcupado.T(r.Context()), mem.UserMessage())
		return
	}
	slog.WarnContext(r.Context(), "no se pudo servir un sitio", "host", r.Host, "ruta", r.URL.Path, "error", err)
	w.Header().Set("Retry-After", "10")
	siteMessage(r.Context(), w, http.StatusServiceUnavailable, textos.ComunidadPortalSitioNoDisponible.T(r.Context()), textos.ComunidadPortalSitioNoSeLeyo.T(r.Context()))
}
