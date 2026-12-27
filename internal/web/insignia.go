package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Insignia del estado del tronco para pegar en un README, al estilo de las de GitHub Actions.
// GET /{org}/{proj}/insignia/verde.svg[?estilo=plano|plano-cuadrado][&agentes=1]

// Estados de la insignia, de mayor a menor prioridad.
const (
	badgeVerde       = "verde"
	badgeSinProbar   = "sin-probar"
	badgeIncidente   = "incidente"
	badgeSinVerifica = "sin-verificador"
	badgeSinDatos    = "sin-datos"
)

// Colores de la insignia. Se miden en insignia_test.go: el texto blanco pasa 4,5:1 sobre cada fondo y cada segmento de
// valor pasa 3:1 contra el blanco y contra el fondo oscuro de un README (#0d1117).
const (
	badgeEtiqueta = "#424a53"
	badgeFondoVde = "#1a7f37"
	badgeFondoNeu = "#5b6673"
	badgeFondoInc = "#c4262e"
	badgeFondoGri = "#6b6f76"
	badgeTexto    = "#ffffff"
)

// Badge es lo que dibuja una insignia.
type Badge struct {
	Kind  string // uno de los badge*
	Label string // «tronco»
	Value string // «verde @142»
}

// BadgeFor es badgeForIn en español.
func BadgeFor(st vbase.Status) Badge {
	return badgeForIn(idioma.ConPeticion(context.Background(), idioma.ES), st)
}

// badgeForIn elige el estado de la insignia con lo mismo que lee la franja de estado.
func badgeForIn(ctx context.Context, st vbase.Status) Badge {
	b := Badge{Label: textos.ComunidadGenteInsTronco.T(ctx)}
	switch {
	case st.Incident:
		b.Kind, b.Value = badgeIncidente, textos.ComunidadGenteInsIncidente.T(ctx)
	case !st.VerifyOn:
		b.Kind, b.Value = badgeSinVerifica, textos.ComunidadGenteInsSinVerificador.T(ctx)
	case st.Green > 0 && st.Unverified == 0:
		b.Kind, b.Value = badgeVerde, textos.ComunidadGenteInsVerde.T(ctx, strconv.FormatUint(st.Green, 10))
	case st.Declared > 0 && st.Unverified == 0:
		b.Kind, b.Value = badgeSinVerifica, textos.ComunidadGenteInsDeclarado.T(ctx)
	default:
		n := st.Unverified
		if n == 0 { // sin @verde y sin contador: todo el tronco está por probar
			n = int(st.Tip)
		}
		b.Kind, b.Value = badgeSinProbar, textos.ComunidadGenteInsSinProbarN.T(ctx, strconv.Itoa(n))
		if st.SinRunner() { // sin número: no hay cola que vaya a bajar
			b.Value = textos.ComunidadGenteInsSinRunner.T(ctx)
			if st.SinConexion {
				b.Value = textos.ComunidadGenteInsSinProbar.T(ctx)
			}
		}
	}
	return b
}

// Anchos de avance de Verdana por carácter ASCII (de 32 a 126), en milésimas de em. Es la fuente que pide la insignia
// (con DejaVu Sans y Geneva de respaldo); cada texto lleva textLength, así que una fuente distinta no desborda.
var verdanaWidths = [95]uint16{
	352, 342, 459, 818, 636, 1076, 727, 269, 454, 454, 636, 818, 364, 454, 364, 454, // espacio ! " # $ % & ' ( ) * + , - . /
	636, 636, 636, 636, 636, 636, 636, 636, 636, 636, // 0-9
	454, 454, 818, 818, 818, 545, 1000, // : ; < = > ? @
	684, 686, 698, 770, 632, 575, 775, 752, 421, 455, 693, 557, 846, 748, 787, 603, 787, 695, 683, 616, 732, 684, 989, 685, 615, 685, // A-Z
	454, 454, 454, 818, 636, 636, // [ \ ] ^ _ `
	600, 623, 521, 623, 595, 352, 623, 633, 274, 344, 592, 274, 973, 633, 607, 623, 623, 427, 521, 394, 633, 592, 818, 592, 592, 525, // a-z
	636, 454, 636, 818, // { | } ~
}

const (
	badgeFontPx   = 11
	badgeHeight   = 20
	badgePad      = 6  // aire a cada lado de un texto
	badgeIconBox  = 10 // el icono del valor
	badgeIconGap  = 4
	badgeFallback = 700 // carácter fuera de ASCII (é, ó, ñ): se mide como una letra media
)

// textWidth mide un texto en píxeles de la insignia, sin librerías, por tabla de caracteres.
func textWidth(s string) int {
	total := 0
	for _, r := range s {
		w := badgeFallback
		if r >= 32 && r <= 126 {
			w = int(verdanaWidths[r-32])
		}
		total += w
	}
	return (total*badgeFontPx + 999) / 1000 // hacia arriba
}

// badgeIcon dibuja el icono del estado en una caja de 10 × 10 que empieza en (x, 5): el estado no depende del color.
func badgeIcon(kind string, x int) string {
	g := fmt.Sprintf(`<g transform="translate(%d 5)" fill="none" stroke="%s" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">`, x, badgeTexto)
	switch kind {
	case badgeCobertura: // un tanto por ciento
		return g + `<path d="M2 8.5L8 1.5"/><path d="M2.5 2.5h.01M7.5 7.5h.01"/></g>`
	case badgePropuestas: // dos líneas que se juntan
		return g + `<path d="M2.5 1.5v7M7.5 8.5V6c0-2-1-3-3-3"/></g>`
	case badgeGasto: // tres barras: un guion delante de una cifra se leería como un menos
		return g + `<path d="M2 8.5v-3M5 8.5v-7M8 8.5v-5"/></g>`
	case badgeVerde:
		return g + `<path d="M1.5 5.2l2.4 2.4 4.6-5.2"/></g>`
	case badgeIncidente:
		return g + `<path d="M5 1.1L9.3 8.7H.7Z"/><path d="M5 3.9v2M5 7.2h.01"/></g>`
	case badgeSinProbar:
		return g + `<circle cx="5" cy="5" r="3.6" stroke-dasharray="2.1 1.7"/></g>`
	case badgeVersion: // una etiqueta
		return g + `<path d="M1.5 1.5h3.6l3.6 3.6-3.6 3.6-3.6-3.6Z"/><path d="M3.5 3.5h.01"/></g>`
	case badgeTareas:
		return g + `<circle cx="5" cy="5" r="3.6"/><path d="M5 5h.01"/></g>`
	default: // sin verificador y sin datos
		return g + `<path d="M1.5 5h7"/></g>`
	}
}

func badgeBg(kind string) string {
	switch kind {
	case badgeVerde:
		return badgeFondoVde
	case badgeIncidente:
		return badgeFondoInc
	case badgeSinProbar, badgeGasto, badgeVersion, badgeTareas, badgeCobertura, badgePropuestas:
		return badgeFondoNeu
	default:
		return badgeFondoGri
	}
}

// RenderBadge dibuja la insignia como SVG sin scripts ni estilos: solo atributos de presentación. estilo es «plano»
// (esquinas redondeadas) o «plano-cuadrado».
func RenderBadge(b Badge, estilo string) []byte {
	lw := textWidth(b.Label) + 2*badgePad
	tw := textWidth(b.Value)
	vw := badgePad + badgeIconBox + badgeIconGap + tw + badgePad
	w := lw + vw
	rx := 3
	if estilo == "plano-cuadrado" {
		rx = 0
	}
	title := html.EscapeString(b.Label + ": " + b.Value)
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="%s">`, w, badgeHeight, w, badgeHeight, title)
	fmt.Fprintf(&sb, `<title>%s</title>`, title)
	fmt.Fprintf(&sb, `<clipPath id="r"><rect width="%d" height="%d" rx="%d"/></clipPath>`, w, badgeHeight, rx)
	fmt.Fprintf(&sb, `<g clip-path="url(#r)"><rect width="%d" height="%d" fill="%s"/><rect x="%d" width="%d" height="%d" fill="%s"/></g>`,
		lw, badgeHeight, badgeEtiqueta, lw, vw, badgeHeight, badgeBg(b.Kind))
	sb.WriteString(badgeIcon(b.Kind, lw+badgePad))
	fmt.Fprintf(&sb, `<g fill="%s" font-family="Verdana,Geneva,'DejaVu Sans',sans-serif" font-size="%d" text-rendering="geometricPrecision">`, badgeTexto, badgeFontPx)
	fmt.Fprintf(&sb, `<text x="%d" y="14" textLength="%d" lengthAdjust="spacingAndGlyphs">%s</text>`, badgePad, textWidth(b.Label), html.EscapeString(b.Label))
	fmt.Fprintf(&sb, `<text x="%d" y="14" textLength="%d" lengthAdjust="spacingAndGlyphs">%s</text>`, lw+badgePad+badgeIconBox+badgeIconGap, tw, html.EscapeString(b.Value))
	sb.WriteString(`</g></svg>`)
	return []byte(sb.String())
}

func (s *Server) badgeVM(ctx context.Context, ref vbase.ProjectRef, visLabel string) vbase.BadgeVM {
	vm := vbase.BadgeVM{Public: s.canView(ctx, ref.Project, nil), Visib: visLabel}
	vm.Manual = s.manualBadges(ctx, ref, vm.Public)
	base := s.abs(ref.Base())
	for i, sh := range community.ReadmeShieldsIn(ctx, base, ref.Project.Name, !ref.Project.IssuesOff) {
		preview := ref.Base() + strings.TrimPrefix(sh.Image, base)
		if i == 0 { // la del estado
			vm.Markdown, vm.Preview = sh.Markdown, preview
			continue
		}
		vm.More = append(vm.More, vbase.BadgeSnippet{ID: "ins-" + sh.Key, Title: sh.Title, Preview: preview, Markdown: sh.Markdown})
	}
	return vm
}

// badgeAccess es lo común de las insignias: el proyecto de la ruta, solo si un anónimo puede leerlo (en cualquier otro caso,
// también si no existe, el mismo 404 vacío, para no revelarlo), y el estilo pedido. Con falso ya contestó.
func (s *Server) badgeAccess(w http.ResponseWriter, r *http.Request) (store.Project, string, bool) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	// Es una imagen pensada para incrustarse en otros sitios: sin esto la política de recursos del sitio (same-origin) la bloquea.
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	ctx := r.Context()
	p, ok := s.badgeProject(r)
	if !ok { // una insignia ya incrustada sigue pintándose cuando su proyecto cambia de dirección
		if org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org")); err == nil && s.movedProject(w, r, org, actorOf(nil)) {
			return p, "", false
		}
	}
	if !ok || !s.canView(ctx, p, nil) {
		badgeNotFound(w)
		return p, "", false
	}
	estilo := r.URL.Query().Get("estilo")
	switch estilo {
	case "", "plano":
		estilo = "plano"
	case "plano-cuadrado":
	default:
		http.Error(w, textos.ComunidadGenteInsEstiloDesconocido.T(ctx), http.StatusBadRequest)
		return p, "", false
	}
	return p, estilo, true
}

// badgeNotFound es la única respuesta de «no hay insignia», con las cabeceras que ya puso badgeAccess: un proyecto que no se ve,
// uno que no existe y una tarea que no existe son indistinguibles.
func badgeNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "public, max-age=10") // corto: al hacer público el proyecto, la imagen aparece enseguida
	http.Error(w, "No encontrado", http.StatusNotFound)   // idioma: no (sin petición: la llaman también otras insignias)
}

// statusBadge sirve la insignia del estado del tronco.
func (s *Server) statusBadge(w http.ResponseWriter, r *http.Request) {
	// Un proyecto que no se ve sin cuenta solo la sirve si una persona la publicó, y con permiso o clave (insignia_publicada.go).
	var p store.Project
	var estilo string
	var ok bool
	cache := badgeCachePublic
	published := false // publicada en un proyecto que no es público: dice el estado y nada más
	if found, exists := s.badgeProject(r); exists && !s.canView(r.Context(), found, nil) {
		published = true
		p, estilo, cache, ok = s.publishedBadge(w, r, analysis.BadgeGreen, authz.ProjectRead)
	} else {
		p, estilo, ok = s.badgeAccess(w, r)
	}
	if !ok {
		return
	}
	ctx := r.Context()
	// «tronco» está reservado para cuando un proyecto tenga varios troncos: hoy solo hay uno y se ignora.
	st, err := s.loadStatus(ctx, p)
	b := Badge{Kind: badgeSinDatos, Label: textos.ComunidadGenteInsTronco.T(ctx), Value: textos.ComunidadGenteInsSinDatos.T(ctx)}
	status := http.StatusOK
	if err != nil {
		if !errors.Is(err, jigd.ErrUnavailable) {
			slog.Error("insignia: jigd devolvió un error", "proyecto", p.Slug, "error", err)
		}
		status = http.StatusServiceUnavailable
	} else {
		b = badgeForIn(ctx, st)
		// ?agentes=1 suma cuántos agentes trabajan, en el valor y, como sale del mismo texto, también en el título accesible.
		if !published && r.URL.Query().Get("agentes") == "1" {
			if n, err := s.com.ActiveAgents(ctx, []uuid.UUID{p.ID}); err == nil && n > 0 { // solo la cuenta: la tarjeta entera cuesta diez veces más
				b.Value += " · " + textos.ComunidadGenteInsAgentes.T(ctx, int(n))
			}
		}
	}
	writeBadgeCached(w, r, RenderBadge(b, estilo), status, cache)
}

// taskBadge sirve la insignia de una tarea: su nombre y cómo acabó la última ejecución que llegó a un resultado, nada más (ni
// @N, ni quién la lanzó, ni parámetros, ni registro). Con la misma regla de quién la ve que la del tronco: solo un proyecto
// público. El nombre solo sale si la punta declara la tarea: la URL no sirve para pintar un texto cualquiera.
func (s *Server) taskBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, ok := s.badgeAccess(w, r)
	if !ok {
		return
	}
	name, ok := strings.CutSuffix(r.PathValue("archivo"), ".svg")
	if !ok || !tasks.ValidName(name) || s.jd == nil || p.JigdUnlinkedName != nil {
		badgeNotFound(w)
		return
	}
	ctx := r.Context()
	defs, err := tasks.Load(ctx, s.jd, p.JigdProject, 0) // sin guardar: una tarea que se quita deja de salir al momento
	if errors.Is(err, tasks.ErrNoSupport) {
		badgeNotFound(w)
		return
	}
	if err != nil { // no se sabe si existe: sin su nombre
		s.logErr(r, err)
		writeBadge(w, r, RenderBadge(Badge{Kind: badgeSinDatos, Label: textos.ComunidadGenteInsTarea.T(ctx), Value: textos.ComunidadGenteInsSinDatos.T(ctx)}, estilo), http.StatusServiceUnavailable)
		return
	}
	if _, declared := defs.Find(name); !declared {
		badgeNotFound(w)
		return
	}
	b, status := Badge{Kind: badgeSinDatos, Label: name, Value: textos.ComunidadGenteInsSinEjecuciones.T(ctx)}, http.StatusOK
	last, err := s.q.LastFinishedTaskRun(ctx, store.LastFinishedTaskRunParams{ProjectID: p.ID, Task: name})
	switch {
	case err == nil:
		b.Kind, b.Value = taskBadgeValue(ctx, last.State)
	case !errors.Is(err, pgx.ErrNoRows):
		s.logErr(r, err)
		b.Value, status = textos.ComunidadGenteInsSinDatos.T(ctx), http.StatusServiceUnavailable
	}
	writeBadge(w, r, RenderBadge(b, estilo), status)
}

// taskBadgeValue es la clase y el texto de un resultado.
func taskBadgeValue(ctx context.Context, state string) (kind, value string) {
	switch state {
	case tasks.RunOK:
		return badgeVerde, textos.ComunidadGenteInsBien.T(ctx)
	case tasks.RunExpired:
		return badgeIncidente, textos.ComunidadGenteInsCaduco.T(ctx)
	case tasks.RunLost:
		return badgeIncidente, textos.ComunidadGenteInsSePerdio.T(ctx)
	}
	return badgeIncidente, textos.ComunidadGenteInsFallo.T(ctx)
}

// Cómo se guarda una insignia: la de un proyecto público, con revalidación; la que se vio con clave o permiso, en ningún sitio.
const (
	badgeCachePublic  = "public, no-cache"
	badgeCachePrivate = "private, no-store"
)

// writeBadge manda el SVG: con ETag y preguntando siempre si salió bien (lo que deja de verse no sale de una copia), sin caché si no.
func writeBadge(w http.ResponseWriter, r *http.Request, body []byte, status int) {
	writeBadgeCached(w, r, body, status, badgeCachePublic)
}

func writeBadgeCached(w http.ResponseWriter, r *http.Request, body []byte, status int, cache string) {
	h := w.Header()
	// Sin scripts ni recursos: aunque alguien abra el SVG directo, no carga nada ni ejecuta nada.
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Type", "image/svg+xml; charset=utf-8")
	if status != http.StatusOK {
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write(body)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h.Set("ETag", etag)
	h.Set("Cache-Control", cache)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// badgeProject busca el proyecto de la ruta sin exigir una sesión.
func (s *Server) badgeProject(r *http.Request) (store.Project, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		return store.Project{}, false
	}
	p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
	if err != nil {
		return store.Project{}, false
	}
	return p, true
}

// etagMatches dice si If-None-Match (una lista, con W/ posible, o *) nombra esta etiqueta.
func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		t = strings.TrimPrefix(t, "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}
