package web

import (
	"bytes"
	"fmt"
	"jighub/internal/mcpsrv"
	"jighub/internal/tope"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/api"
	"jighub/internal/config"
	"jighub/internal/diseno"
	"jighub/internal/obs"
	"jighub/internal/releases"
	"jighub/internal/tasks"
)

// Endurecimiento HTTP de la web (docs/SEGURIDAD.md): cabeceras que dependen de la ruta, caché de lo que depende de la
// sesión, límite de uso por IP, tope de cuerpo, plazos de escritura y /.well-known/security.txt.

const (
	// globalRatePerMinute es el tope de peticiones dinámicas por IP y minuto: generoso, solo frena abuso evidente.
	globalRatePerMinute = 600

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
}

type window struct {
	start time.Time
	n     int
}

func newWindowLimiter(max int, w time.Duration) *windowLimiter {
	return &windowLimiter{max: max, window: w, now: time.Now, m: map[string]*window{}}
}

// allow cuenta una petición. Si ya no cabe, dice cuánto falta para la ventana siguiente.
func (l *windowLimiter) allow(key string) (ok bool, retry time.Duration) {
	key = tope.OriginKey(key)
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
		l.m[key] = &window{start: now, n: 1}
		return true, 0
	}
	if w.n >= l.max {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.n++
	return true, 0
}

// unlimited son las rutas que no cuentan para el límite: lo estático y las sondas de salud.
func unlimited(path string) bool {
	return strings.HasPrefix(path, "/static/") || path == "/salud" || path == "/listo" || path == "/metrics"
}

func bodyLimit(path string) int64 {
	switch {
	case strings.HasPrefix(path, registryPrefix): // va primero: un paquete puede llamarse «propuestas» o «subir»
		return registryBodyLimit(path)
	case api.IsIssueArchiveUpload(path): // un archivo de issues, como en la web
		return issueLoadBodyLimit
	case api.IsReleaseAssetUpload(path): // un adjunto de una versión
		return releases.MaxAttachmentSize + 1
	case strings.HasPrefix(path, "/api/"):
		return bodyLimitAPI
	case path == "/mcp": // lleva los mismos archivos que la API (mcpsrv los recibe con ritmo, plazo y tope)
		return mcpsrv.MaxBody
	case strings.HasPrefix(path, mirrorHookPrefix):
		return bodyLimitHook
	case strings.HasPrefix(path, tasks.OutboxPrefix): // un archivo de una ejecución, de hasta 25 MiB
		return bodyLimitTaskOutbox
	case isFilesUpload(path): // archivos y carpetas (code_subir.go)
		return uploadBodyMax
	case isFilesReview(path):
		return uploadReviewBody
	case strings.Contains(path, "/propuestas"):
		return bodyLimitProposals
	case path == fragmentsPath || strings.HasPrefix(path, fragmentsPath+"/"):
		return fragmentFormBody
	case isFileEditor(path): // un archivo de hasta 1 MiB codificado en un formulario
		return maxEditBody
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
func isFilesUpload(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 4 && p[3] == "subir"
}

func isFilesReview(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 5 && p[3] == "subir" && p[4] == "revisar"
}

// isFileEditor: «/organización/proyecto/editar» o su vista previa (code_edicion.go).
func isFileEditor(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 4 && (p[3] == "editar" || p[3] == "vista-previa-readme")
}

// bearsToken dice si es una petición a la API o a /mcp que trae un token.
func bearsToken(r *http.Request) bool {
	scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.EqualFold(scheme, "Bearer") && (strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, registryPrefix))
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

// guard aplica el límite de uso por IP (la que dejó clientAddr, ip_cliente.go) y pone un tope al cuerpo de las
// escrituras.
func (s *Server) guard(next http.Handler) http.Handler {
	return s.guardWith(next, newWindowLimiter(globalRatePerMinute, time.Minute))
}

func (s *Server) guardWith(next http.Handler, lim *windowLimiter) http.Handler {
	// En una instalación de empresa el enjambre de una organización suele salir por una sola dirección: a la API y a /mcp
	// con token se les deja llegar hasta su cupo (un token que no vale sigue contando como anónimo, en la API).
	var withToken *windowLimiter
	if s.cfg.Mode == config.ModeSingle && s.cfg.OrgAgentsPerMinute > globalRatePerMinute {
		withToken = newWindowLimiter(s.cfg.OrgAgentsPerMinute, time.Minute)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := routePath(r.URL)
		if !unlimited(path) {
			l := lim
			if withToken != nil && bearsToken(r) {
				l = withToken
			}
			if ok, retry := l.allow(clientIP(r)); !ok {
				obs.CountRateLimited(obs.LimiterGlobal)
				secs := int(retry/time.Second) + 1
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				wait := strconv.Itoa(secs) + " s"
				limit := fmt.Sprintf(" (el máximo es %d por minuto)", l.max)
				refuseEarly(w, r, http.StatusTooManyRequests, "Demasiadas peticiones seguidas", "Llegaste al máximo de peticiones desde tu dirección"+limit+". Espera "+wait+", vuelve atrás y envía de nuevo.",
					"Demasiadas peticiones desde tu dirección"+limit+". Espera "+wait+" y vuelve a intentar.")
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			max := bodyLimit(path)
			if r.ContentLength > max {
				obs.CountBodyTooLarge()
				detail := "Vuelve atrás y acórtalo, o súbelo como archivo."
				if isIssueLoadUpload(r.URL.Path) {
					detail = "El archivo de issues puede pesar hasta 256 MiB. Vuelve atrás y elige otro."
				}
				if isIssueCSVUpload(r.URL.Path) {
					detail = "El CSV puede pesar hasta 5 MiB. Pártelo en varios: lo ya importado no se duplica."
				}
				refuseEarly(w, r, http.StatusRequestEntityTooLarge, "Es demasiado grande para enviarlo", detail,
					"El cuerpo de la petición es demasiado grande.")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, max)
		}
		next.ServeHTTP(w, r)
	})
}

// refuseEarly rechaza antes de atender: a un navegador, la página de error (sin consultar nada); a un programa, una línea.
func refuseEarly(w http.ResponseWriter, r *http.Request, status int, head, detail, plain string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	setNotice(w, r, head+". "+detail)
	var body bytes.Buffer
	browser := r.Header.Get("HX-Request") != "" || strings.Contains(r.Header.Get("Accept"), "text/html")
	if !browser || errorPage(unreadSessionError(r, status, head, detail)).Render(r.Context(), &body) != nil {
		http.Error(w, plain, status)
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
