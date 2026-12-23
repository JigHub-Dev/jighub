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

	"jighub/internal/jigd"
	"jighub/internal/store"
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

// BadgeFor elige el estado de la insignia con lo mismo que lee la franja de estado.
func BadgeFor(st Status) Badge {
	b := Badge{Label: "tronco"}
	switch {
	case st.Incident:
		b.Kind, b.Value = badgeIncidente, "incidente"
	case !st.VerifyOn:
		b.Kind, b.Value = badgeSinVerifica, "sin verificador"
	case st.Green > 0 && st.Unverified == 0:
		b.Kind, b.Value = badgeVerde, "verde @"+strconv.FormatUint(st.Green, 10)
	default:
		n := st.Unverified
		if n == 0 { // sin @verde y sin contador: todo el tronco está por probar
			n = int(st.Tip)
		}
		b.Kind, b.Value = badgeSinProbar, "sin probar ("+strconv.Itoa(n)+")"
		if st.sinRunner() { // sin número: no hay cola que vaya a bajar
			b.Value = "sin probar, sin runner"
			if st.SinConexion {
				b.Value = "sin probar"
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
	case badgeVerde:
		return g + `<path d="M1.5 5.2l2.4 2.4 4.6-5.2"/></g>`
	case badgeIncidente:
		return g + `<path d="M5 1.1L9.3 8.7H.7Z"/><path d="M5 3.9v2M5 7.2h.01"/></g>`
	case badgeSinProbar:
		return g + `<circle cx="5" cy="5" r="3.6" stroke-dasharray="2.1 1.7"/></g>`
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
	case badgeSinProbar:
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

// badgeMarkdown es lo que se pega en un README: la imagen enlazada al tronco del proyecto.
func badgeMarkdown(baseURL string, ref ProjectRef) string {
	base := strings.TrimRight(baseURL, "/") + ref.Base()
	return "[![Estado del tronco de " + ref.Project.Name + "](" + base + "/insignia/verde.svg)](" + base + "/tronco)"
}

// BadgeVM es lo que enseña Ajustes del proyecto sobre la insignia.
type BadgeVM struct {
	Public   bool   // solo un proyecto público la sirve
	Markdown string // lo que se pega en el README
	Preview  string // ruta de la imagen (la del propio sitio)
	Visib    string // «Privado», «Interno»…, para decir por qué no se ve
}

func (s *Server) badgeVM(ctx context.Context, ref ProjectRef, visLabel string) BadgeVM {
	return BadgeVM{
		Public:   s.canView(ctx, ref.Project, nil),
		Markdown: badgeMarkdown(s.cfg.BaseURL, ref),
		Preview:  ref.Base() + "/insignia/verde.svg",
		Visib:    visLabel,
	}
}

// statusBadge sirve la insignia del estado del tronco. Solo existe para lo que un anónimo puede leer: en cualquier otro caso (privado, interno,
// o un proyecto que no existe) responde el mismo 404 vacío, para no revelar que el proyecto existe.
func (s *Server) statusBadge(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	// Es una imagen pensada para incrustarse en otros sitios: sin esto la política de recursos del sitio (same-origin) la bloquea.
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	ctx := r.Context()
	p, ok := s.badgeProject(r)
	if !ok { // una insignia ya incrustada sigue pintándose cuando su proyecto cambia de dirección
		if org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org")); err == nil && s.movedProject(w, r, org, actorOf(nil)) {
			return
		}
	}
	if !ok || !s.canView(ctx, p, nil) {
		h.Set("Cache-Control", "public, max-age=10") // corto: al hacer público el proyecto, la imagen aparece enseguida
		http.Error(w, "No encontrado", http.StatusNotFound)
		return
	}
	estilo := r.URL.Query().Get("estilo")
	switch estilo {
	case "", "plano":
		estilo = "plano"
	case "plano-cuadrado":
	default:
		http.Error(w, "estilo desconocido: usa plano o plano-cuadrado", http.StatusBadRequest)
		return
	}
	// «tronco» está reservado para cuando un proyecto tenga varios troncos: hoy solo hay uno y se ignora.
	st, err := s.loadStatus(ctx, p)
	b := Badge{Kind: badgeSinDatos, Label: "tronco", Value: "sin datos"}
	status := http.StatusOK
	if err != nil {
		if !errors.Is(err, jigd.ErrUnavailable) {
			slog.Error("insignia: jigd devolvió un error", "proyecto", p.Slug, "error", err)
		}
		status = http.StatusServiceUnavailable
	} else {
		b = BadgeFor(st)
		// ?agentes=1 suma cuántos agentes trabajan, en el valor y, como sale del mismo texto, también en el título accesible.
		if r.URL.Query().Get("agentes") == "1" {
			if cs, err := s.com.CardsOf(ctx, []uuid.UUID{p.ID}); err == nil && len(cs) == 1 && cs[0].Agents24h > 0 {
				b.Value += " · " + numPlural(cs[0].Agents24h, "agente trabajando", "agentes trabajando")
			}
		}
	}
	body := RenderBadge(b, estilo)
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
	h.Set("Cache-Control", "public, max-age=60")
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
