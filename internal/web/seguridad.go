package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/api"
	"jighub/internal/config"
	"jighub/internal/diseno"
	"jighub/internal/idioma"
	"jighub/internal/mcpsrv"
	"jighub/internal/migrate"
	"jighub/internal/obs"
	"jighub/internal/packages"
	"jighub/internal/releases"
	"jighub/internal/ritmo"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/web/vistas/vtrabajo"
)

// Endurecimiento HTTP de la web (docs/SEGURIDAD.md): cabeceras que dependen de la ruta, caché de lo que depende de la
// sesión, límite de uso por IP, tope de cuerpo, plazos de escritura y /.well-known/security.txt.

const (
	// globalRatePerMinute es el tope de peticiones dinámicas por IP y minuto: generoso, solo frena abuso evidente.
	globalRatePerMinute = ritmo.DefaultWeb

	bodyLimitWeb        = 256 << 10 // formularios y JSON de la web
	bodyLimitTaskOutbox = 26 << 20  // el buzón de las tareas (ejecuciones.go pone el tope de cada petición)
	bodyLimitProposals  = 4 << 20   // propuestas: llevan parches y archivos (writerMax)
	bodyLimitAPI        = 16 << 20  // /api/: cada ruta aprieta el suyo (propuestas 12 MiB, incidencias 256 KiB)
)

// writeBudget es el plazo para escribir una respuesta. Las que transmiten (SSE) lo quitan al empezar.
var writeBudget = 5 * time.Minute

// HTTPServer es el servidor HTTP con los plazos y topes de jighub. No lleva WriteTimeout global: hay respuestas largas
// (SSE, archivos grandes); el plazo de escritura lo pone guard por petición y lo quita quien transmite.
func HTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
}

// --- límite de uso ---

// windowLimiter cuenta peticiones por clave en ventanas fijas. Guarda un contador por clave (no una lista de instantes),
// así que su memoria no crece con el tráfico de una IP.
type windowLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	m      map[string]*window
	// limit, si está, es el máximo que rige ahora (la administración lo cambia en marcha); si no, max.
	limit func() int
}

// top es el máximo que rige en esta petición.
func (l *windowLimiter) top() int {
	if l.limit != nil {
		return l.limit()
	}
	return l.max
}

type window struct {
	start time.Time
	N     int `json:"-"`
}

func newWindowLimiter(max int, w time.Duration) *windowLimiter {
	return &windowLimiter{max: max, window: w, now: time.Now, m: map[string]*window{}}
}

// allow cuenta una petición. Si ya no cabe, dice cuánto falta para la ventana siguiente.
func (l *windowLimiter) allow(key string) (ok bool, retry time.Duration) {
	key = tope.OriginKey(key)
	top := l.top() // antes del candado: puede tener que leer la base
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.m[key]
	if w == nil || now.Sub(w.start) >= l.window {
		if len(l.m) >= 20000 { // limpieza: fuera las ventanas vencidas; si aun así hay demasiadas, se reinicia
			for k, v := range l.m {
				if now.Sub(v.start) >= l.window {
					delete(l.m, k)
				}
			}
			if len(l.m) >= 50000 {
				l.m = map[string]*window{}
			}
		}
		l.m[key] = &window{start: now, N: 1}
		return true, 0
	}
	if w.N >= top {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.N++
	return true, 0
}

// unlimited son las rutas que no cuentan para el límite: lo estático y las sondas de salud.
func unlimited(path string) bool {
	return strings.HasPrefix(path, "/static/") || path == "/salud" || path == "/listo" || path == "/metrics"
}

func bodyLimit(path string) int64 {
	switch {
	case registryPath(path): // va primero: un paquete puede llamarse «propuestas» o «subir»
		return registryBodyLimit(path)
	case api.IsIssueArchiveUpload(path): // un archivo de issues, como en la web
		return issueLoadBodyLimit
	case api.IsReleaseAssetUpload(path): // un adjunto de una versión
		return releases.MaxAttachmentSize + 1
	case strings.HasPrefix(path, "/api/") && strings.Contains(path, "/proposals"): // crece con los topes subidos
		return max(bodyLimitAPI, api.MaxProposalBody())
	case strings.HasPrefix(path, "/api/"):
		return bodyLimitAPI
	case isWikiImport(path): // el zip de una wiki (wiki_importar.go), con lo que añade el formulario
		return migrate.WikiZipMax + 64<<10
	case isDiscussionImport(path): // el zip de unas discusiones (discusiones_importar.go)
		return migrate.DiscussionZipMax + 64<<10
	case isWikiImages(path):
		return coverBodyLimit
	case isWikiPath(path) && !reserved[strings.SplitN(path, "/", 3)[1]]: // una página de 256 KiB codificada en un formulario
		return wikiBodyLimit
	case path == "/mcp": // lleva los mismos archivos que la API (mcpsrv los recibe con ritmo, plazo y tope)
		return mcpsrv.MaxBody
	case strings.HasPrefix(path, tasks.OutboxPrefix): // un archivo de una ejecución, de hasta 25 MiB
		return bodyLimitTaskOutbox
	case isFilesUpload(path): // archivos y carpetas (code_subir.go)
		return uploadBodyMax
	case isFilesReview(path):
		return uploadReviewBody
	case isPatchForm(path): // un parche de 4 MiB, en base64 desde la vista previa (code_parche.go)
		return patchFormMax
	case strings.Contains(path, "/propuestas"):
		return bodyLimitProposals
	case isFileEditor(path): // un archivo de hasta 1 MiB codificado en un formulario
		return vcodigo.MaxEditBody
	case isIssueLoadUpload(path):
		return issueLoadBodyLimit
	case isIssueCSVUpload(path):
		return issueCSVBodyLimit
	case isAttachmentUpload(path):
		return attachmentBodyLimit
	case isCoverUpload(path), isShotUpload(path), isIssueImageUpload(path):
		return coverBodyLimit
	case isPhotoUpload(path):
		return photoBodyLimit
	case path == "/ajustes/perfil/diseno" || strings.HasPrefix(path, "/orgs/") && strings.HasSuffix(path, "/diseno") && strings.Count(path, "/") == 3: // HTML y CSS hasta 256 KiB, codificados en un formulario
		return 4 * diseno.MaxSource
	case isSAMLACS(path): // una respuesta con muchos grupos pasa del tope de formularios
		return maxACSBody
	case isSAMLForm(path): // puede llevar los metadatos del proveedor pegados
		return maxSAMLForm
	}
	return bodyLimitWeb
}

// isFilesUpload: «/organización/proyecto/subir»; isFilesReview, su revisión previa.
func isPatchForm(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 4 && p[3] == "parche"
}

func isFilesUpload(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 4 && p[3] == "subir"
}

func isFilesReview(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 5 && p[3] == "subir" && p[4] == "revisar"
}

// isFileEditor: «/organización/proyecto/editar», su vista previa y su color (code_edicion.go) o «…/varios» (code_varios.go).
func isFileEditor(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 4 && (p[3] == "editar" || p[3] == "vista-previa-archivo" || p[3] == "color-archivo" || p[3] == "varios")
}

// bearsToken dice si es una petición a la API o a /mcp que trae un token.
func bearsToken(r *http.Request) bool {
	if registryPath(r.URL.Path) { // cargo manda el token suelto; pip y docker, como Basic
		return r.Header.Get("Authorization") != ""
	}
	scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.EqualFold(scheme, "Bearer") && (strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp")
}

// routePath es la dirección partida como la parte el enrutador: cada segmento decodificado, con las barras que iban dentro de él
// (%2F) sin convertirse en separadores. Lo que decida por el principio, el final o los segmentos de una dirección antes de que haya
// ruta casada usa esta y no r.URL.Path.
func routePath(u *url.URL) string {
	segs := strings.Split(u.EscapedPath(), "/")
	for i, seg := range segs {
		if s, err := url.PathUnescape(seg); err == nil {
			segs[i] = strings.ReplaceAll(s, "/", "%2F")
		}
	}
	return strings.Join(segs, "/")
}

// guard aplica el límite de uso y pone un tope al cuerpo de las escrituras. Por IP (la que dejó clientAddr, ip_cliente.go)
// cuenta solo quien no se identifica; con sesión o token verificados se cuenta por cuenta (probadas.go).
func (s *Server) guard(next http.Handler) http.Handler {
	lim := newWindowLimiter(globalRatePerMinute, time.Minute)
	lim.limit = func() int { return s.limits.Value(ritmo.Web, globalRatePerMinute) }
	return s.guardWith(next, lim)
}

func (s *Server) guardWith(next http.Handler, lim *windowLimiter) http.Handler {
	// En una instalación de empresa el enjambre de una organización suele salir por una sola dirección: a la API y a /mcp
	// con token se les deja llegar hasta su cupo (un token que no vale sigue contando como anónimo, en la API).
	// El cupo mayor de los dos que comparten quienes llevan token; 0 en la nube, donde no hay excepción.
	tokenTop := func() int {
		if s.cfg.Mode != config.ModeSingle {
			return 0
		}
		return max(s.limits.Value(ritmo.OrgAgents, s.cfg.OrgAgentsPerMinute), s.limits.Value(ritmo.Token, ritmo.DefaultToken))
	}
	var withToken *windowLimiter
	if s.cfg.Mode == config.ModeSingle {
		withToken = newWindowLimiter(s.cfg.OrgAgentsPerMinute, time.Minute)
		withToken.limit = tokenTop
	}
	// Los cupos de quien ya se identificó, por cuenta: el de las pantallas y el de la API, /mcp y los paquetes, que no es
	// menor que los suyos propios (esos se aplican después, con sus cabeceras).
	proven := &provenCreds{}
	bySession := newWindowLimiter(globalRatePerMinute, time.Minute)
	bySession.limit = lim.top
	byToken := newWindowLimiter(globalRatePerMinute, time.Minute)
	byToken.limit = func() int {
		return max(lim.top(), s.limits.Value(ritmo.OrgAgents, s.cfg.OrgAgentsPerMinute), s.limits.Value(ritmo.Token, ritmo.DefaultToken),
			s.limits.Value(ritmo.Account, ritmo.DefaultAccount))
	}
	accountLimit := func(by string) *windowLimiter {
		if by == tope.ByCookie {
			return bySession
		}
		return byToken
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := routePath(r.URL)
		if !unlimited(path) {
			l := lim
			if withToken != nil && bearsToken(r) && withToken.top() > s.limits.Value(ritmo.Web, globalRatePerMinute) {
				l = withToken
			}
			ip := clientIP(r)
			sum, by := credential(r)
			account := ""
			if by != "" {
				account = proven.account(sum)
			}
			charged, key, scope, whose := l, ip, "address", textos.CodigoAnalisisDesdeDireccion
			if account != "" {
				charged, key, scope, whose = accountLimit(by), account, "account", textos.CodigoAnalisisDeTuCuenta
			}
			if ok, retry := charged.allow(key); !ok {
				obs.CountRateLimited(obs.LimiterGlobal)
				tooMany(w, r, scope, whose, charged.top(), int(retry/time.Second)+1)
				return
			}
			r = r.WithContext(tope.WatchIdentity(r.Context(), func(as, who string) {
				if as != tope.ByBody {
					if as != by {
						return
					}
					proven.put(sum, who)
				}
				// Si la cuenta ya gastó su cupo, se queda también en el de la dirección.
				if account == "" {
					if ok, _ := accountLimit(as).allow(who); ok {
						l.refund(ip)
					}
				}
			}, func(as string) {
				if as != by {
					return
				}
				proven.drop(sum)
				if account != "" { // entró por el cupo de su cuenta: el fallo cuenta contra la dirección
					l.allow(ip)
				}
			}))
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			max := bodyLimit(path)
			if r.ContentLength > max {
				obs.CountBodyTooLarge()
				detail := textos.CodigoAnalisisAcortalo.T(r.Context())
				if isIssueLoadUpload(r.URL.Path) {
					detail = textos.CodigoAnalisisTopeIssues.T(r.Context())
				}
				if isIssueCSVUpload(r.URL.Path) {
					detail = textos.CodigoAnalisisTopeCSV.T(r.Context())
				}
				plain := "El cuerpo de la petición es demasiado grande." // idioma: no
				if registryPath(path) {
					plain = packages.TooLargeMsgFor(registryFormat(path))
				}
				refuseEarly(w, r, http.StatusRequestEntityTooLarge, textos.CodigoAnalisisMuyGrande.T(r.Context()), detail, plain)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, max)
		}
		next.ServeHTTP(w, r)
	})
}

// tooMany es el 429 de la puerta: qué cupo fue y cuándo reintentar; a la API y a /mcp, en su forma de error.
func tooMany(w http.ResponseWriter, r *http.Request, scope string, whose idioma.Texto, top, secs int) {
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	wait := strconv.Itoa(secs) + " s"
	limit := fmt.Sprintf(" (el máximo es %d por minuto)", top)                                                       // idioma: no
	plain := "Demasiadas peticiones " + whose.En(idioma.ES) + limit + ". Espera " + wait + " y vuelve a intentar." + // idioma: no
		" Ese tope lo puede subir la administración de esta instalación." // idioma: no
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "rate_limited", "message": apiSpoken(r, http.StatusTooManyRequests, plain),
			"details": map[string]any{"scope": scope, "limit_per_minute": top, "remaining": 0, "retry_after_seconds": secs}}})
		return
	}
	next := textos.CodigoAnalisisLlegaste
	if r.Method == http.MethodGet || r.Method == http.MethodHead { // no se había enviado nada: basta recargar
		next = textos.CodigoAnalisisLlegasteLeyendo
	}
	refuseEarly(w, r, http.StatusTooManyRequests, textos.CodigoAnalisisSeguidas.T(r.Context()),
		next.T(r.Context(), whose.T(r.Context()), top, wait)+" "+textos.TopesLoSube.T(r.Context()), plain)
}

// refuseEarly rechaza antes de atender: a un navegador, la página de error (sin consultar nada); a un programa, una línea.
func refuseEarly(w http.ResponseWriter, r *http.Request, status int, head, detail, plain string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	setNotice(w, r, head+". "+detail)
	if registryPath(r.URL.Path) { // npm y curl: la forma del registro, no la página ni texto suelto
		regRefuse(w, status, plain)
		return
	}
	var body bytes.Buffer
	browser := r.Header.Get("HX-Request") != "" || strings.Contains(r.Header.Get("Accept"), "text/html")
	if !browser || vtrabajo.ErrorPage(unreadSessionError(r, status, head, detail)).Render(r.Context(), &body) != nil {
		http.Error(w, apiSpoken(r, status, plain), status)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// --- cabeceras y caché ---

// crossOriginPrefixes son las rutas que otros orígenes leen a propósito (claves públicas, metadatos OAuth, API, token).
// Los scripts del marco de diagramas también: el marco tiene un origen opaco, distinto de este (marco.go).
var crossOriginPrefixes = []string{"/.well-known/", "/api/", "/oauth/", "/static/marco-"}

func crossOrigin(path string) bool {
	for _, p := range crossOriginPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// setIsolationHeaders pone las cabeceras de aislamiento entre orígenes.
func setIsolationHeaders(h http.Header, path string) {
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	// Las tipografías y las imágenes del diseño de un perfil las pide un marco aislado, de origen opaco (diseno.go).
	font := strings.HasPrefix(path, "/static/") && strings.HasSuffix(path, ".woff2")
	if font {
		h.Set("Access-Control-Allow-Origin", "*")
	}
	if crossOrigin(path) || font || isDesignImage(path) {
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	} else {
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
	}
}

// guardWriter completa la respuesta justo antes de que salga la primera cabecera:
//   - Cache-Control: no-store en HTML y JSON que dependen de la sesión (render pone "private, no-cache"; aquí sube a
//     no-store). No toca /static ni lo que ya decidió su caché (archivos inmutables por @N, ETag).
//   - Un 304 tampoco se toca: sus cabeceras sustituyen las de la copia que el navegador ya guardó, y un no-store ahí
//     impediría volver a revalidarla.
//   - Una respuesta que transmite (text/event-stream) quita los plazos de lectura y escritura de la conexión.
//   - Las descargas (con Content-Disposition) y los flujos de eventos se escriben con un plazo que se renueva (tope.Sender).
type guardWriter struct {
	http.ResponseWriter
	path string
	sent bool
	send *tope.Sender // nil en las respuestas corrientes, que se quedan con writeBudget
}

func (w *guardWriter) prepare(status int) {
	if w.sent {
		return
	}
	w.sent = true
	h := w.Header()
	ct := h.Get("Content-Type")
	if strings.HasPrefix(ct, "text/event-stream") {
		rc := http.NewResponseController(w.ResponseWriter)
		_ = rc.SetWriteDeadline(time.Time{})
		_ = rc.SetReadDeadline(time.Time{})
		w.send = tope.NewSender(w.ResponseWriter, true)
		return
	}
	if h.Get("Content-Disposition") != "" {
		w.send = tope.NewSender(w.ResponseWriter, false)
	}
	if strings.HasPrefix(w.path, "/static/") || status == http.StatusNotModified {
		return
	}
	// La API va con token, no con sesión: sus lecturas conservan el «private, no-cache» con ETag de docs/API.md.
	ofSession := !strings.HasPrefix(w.path, "/api/v1/") && (ct == "" || strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/json"))
	if cc := h.Get("Cache-Control"); cc == "" || (cc == "private, no-cache" && ofSession) {
		h.Set("Cache-Control", "no-store")
	}
}

func (w *guardWriter) WriteHeader(code int) { w.prepare(code); w.ResponseWriter.WriteHeader(code) }
func (w *guardWriter) Write(b []byte) (int, error) {
	w.prepare(http.StatusOK)
	if w.send != nil {
		return w.send.Write(b)
	}
	return w.ResponseWriter.Write(b)
}
func (w *guardWriter) Flush() {
	w.prepare(http.StatusOK)
	if w.send != nil {
		_ = w.send.Flush() // el fallo se queda en send: la escritura siguiente lo devuelve
		return
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap deja que http.ResponseController llegue a la conexión.
func (w *guardWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// --- security.txt ---

// registerSeguridad registra /.well-known/security.txt (RFC 9116). Sin JIGHUB_SECURITY_CONTACT no se sirve.
func (s *Server) registerSeguridad(g *http.ServeMux) {
	if s.cfg.SecurityContact == "" {
		return
	}
	g.HandleFunc("GET /.well-known/security.txt", s.securityTxt)
}

func (s *Server) securityTxt(w http.ResponseWriter, r *http.Request) {
	contact := s.cfg.SecurityContact
	if !strings.Contains(contact, ":") && strings.Contains(contact, "@") {
		contact = "mailto:" + contact
	}
	// Expires es obligatorio en el RFC. Se renueva con cada petición (180 días, al día): lo que dice el archivo siempre
	// es vigente mientras la instalación esté viva.
	exp := time.Now().UTC().Add(180 * 24 * time.Hour).Truncate(24 * time.Hour)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprintf(w, "Contact: %s\nExpires: %s\nPreferred-Languages: es, en\nCanonical: %s/.well-known/security.txt\n",
		contact, exp.Format(time.RFC3339), strings.TrimRight(s.cfg.BaseURL, "/"))
}
