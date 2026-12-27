// Package sites es la parte sin base de datos del sitio web de un proyecto (docs/diseno/SITIOS.md): qué dominio de sitios se
// admite, cómo se llama cada sitio, qué archivo del tronco pide una dirección y los pases firmados de los sitios que no son
// públicos.
package sites

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"

	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/textos"
)

// Cuándo se publica: al entrar cada cambio o solo lo probado.
const (
	ModeTrunk = "tronco"
	ModeGreen = "verde"
)

const (
	// MaxFile es lo más que pesa un archivo que se sirve.
	MaxFile = 25 << 20
	// MaxFolder es lo más largo que puede ser la carpeta publicada.
	MaxFolder = 500
	// maxURLPath es lo más larga que puede ser la ruta que se pide.
	maxURLPath = 2000
	// maxLabel deja sitio, dentro de los 63 de una etiqueta de DNS, para el prefijo de la vista previa (15).
	maxLabel = 48
)

var (
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// plainPart: sin «--», sin guiones en los extremos, sin puntos ni guiones bajos. Con las dos partes así,
	// «proyecto--organización» se parte de una sola manera.
	plainPart = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// previewName es un nombre de proyecto que haría pasar su etiqueta por la vista previa de otra.
	previewName = regexp.MustCompile(`^ver[0-9]+$`)
	previewHost = regexp.MustCompile(`^ver([1-9][0-9]{0,9})--(.+)$`)
)

// ParseDomain comprueba JIGHUB_SITES_DOMAIN («dominio» o «dominio:puerto») contra la dirección de jighub y lo devuelve
// normalizado. El dominio de sitios sirve páginas escritas por cualquiera: no puede ser el de jighub, ni su subdominio, ni su
// dominio superior, ni compartir con él el dominio registrable (un subdominio de jighub podría plantarle cookies).
func ParseDomain(value, baseURL string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	host, port := v, ""
	if strings.Contains(v, ":") {
		h, p, err := net.SplitHostPort(v)
		if err != nil {
			return "", errors.New("se escribe «dominio» o «dominio:puerto», sin https:// ni barras") // idioma: no
		}
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("puerto %q inválido", p) // idioma: no
		}
		host, port = h, p
	}
	host = strings.TrimSuffix(host, ".")
	labels := strings.Split(host, ".")
	if len(labels) < 2 || len(host) > 253-64 || net.ParseIP(host) != nil {
		return "", errors.New("hace falta un nombre de dominio con al menos un punto, no una dirección IP") // idioma: no
	}
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", errors.New("solo letras sin acentos, cifras y guiones (un dominio con otros caracteres se escribe en punycode)") // idioma: no
		}
	}
	if last := labels[len(labels)-1]; strings.Trim(last, "0123456789") == "" {
		return "", errors.New("hace falta un nombre de dominio, no una dirección IP") // idioma: no
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("JIGHUB_BASE_URL: %w", err) // idioma: no
	}
	base := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if base == "" {
		return "", errors.New("JIGHUB_BASE_URL no tiene nombre de host") // idioma: no
	}
	if base == host || strings.HasSuffix(host, "."+base) || strings.HasSuffix(base, "."+host) {
		return "", fmt.Errorf("tiene que ser un dominio distinto del de jighub (%s), no el mismo ni un subdominio", base) // idioma: no
	}
	if net.ParseIP(base) == nil && registrable(base) == registrable(host) {
		return "", fmt.Errorf("comparte dominio registrable con jighub (%s): usa otro dominio", base) // idioma: no
	}
	if port != "" {
		return host + ":" + port, nil
	}
	return host, nil
}

// registrable es el dominio que se compra; de lo que no lo tiene (un sufijo público, «localhost»), el nombre entero.
func registrable(host string) string {
	r, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return r
}

// HostLabel dice si el host de una petición es del dominio de sitios y, si lo es, qué etiqueta pide. El dominio a secas y los
// niveles de más son suyos sin etiqueta: se responde que no hay nada, nunca jighub.
func HostLabel(requestHost, domain string) (label string, ours bool) {
	h := requestHost
	if hp, _, err := net.SplitHostPort(h); err == nil {
		h = hp
	}
	h = strings.ToLower(strings.TrimRight(h, "."))
	d := domain
	if hp, _, err := net.SplitHostPort(d); err == nil {
		d = hp
	}
	if d == "" {
		return "", false
	}
	if h == d {
		return "", true
	}
	rest, ok := strings.CutSuffix(h, "."+d)
	if !ok {
		return "", false
	}
	if !dnsLabel.MatchString(rest) {
		return "", true
	}
	return rest, true
}

// Label es la etiqueta de host del sitio de un proyecto. La forma llana es «proyecto--organización»; lo que no quepa o sea
// ambiguo (o se pueda confundir con una vista previa o con un nombre reservado de DNS, con «--» en el tercer y cuarto
// carácter) lleva los nombres recortados y una huella del proyecto, sin «--», así que las dos formas no chocan.
func Label(org, project string, id uuid.UUID) string {
	project = nombres.Key(project) // una etiqueta DNS no distingue mayúsculas
	l := project + "--" + org
	if plainPart.MatchString(project) && plainPart.MatchString(org) && !previewName.MatchString(project) &&
		len(l) <= maxLabel && l[2:4] != "--" {
		return l
	}
	sum := sha256.Sum256(id[:])
	name := slugPart(project, 18)
	if name == "" {
		name = "p"
	}
	if o := slugPart(org, 11); o != "" {
		name += "-" + o
	}
	return name + "-" + hex.EncodeToString(sum[:8])
}

// slugPart deja s en letras y cifras separadas por un guion, con n caracteres como mucho.
func slugPart(s string, n int) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(c)
			continue
		}
		dash = true
	}
	out := b.String()
	if len(out) > n {
		out = out[:n]
	}
	return strings.TrimRight(out, "-")
}

// SplitPreview separa la etiqueta de un host: la del sitio y, si es una vista previa, su @N (0 si no lo es).
func SplitPreview(host string) (label string, tx uint64) {
	m := previewHost.FindStringSubmatch(host)
	if m == nil {
		return host, 0
	}
	n, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return host, 0
	}
	return m[2], n
}

// OrgInLabel es la organización que nombra la etiqueta de un host (también la de una vista previa) escrita en su forma llana,
// «proyecto--organización». La forma recortada no la nombra entera.
func OrgInLabel(host string) (string, bool) {
	label, _ := SplitPreview(host)
	project, org, ok := strings.Cut(label, "--")
	if !ok || !plainPart.MatchString(project) || !plainPart.MatchString(org) {
		return "", false
	}
	return org, true
}

// PreviewLabel es la etiqueta de host de la vista previa de @tx; false si no cabe o tx no vale.
func PreviewLabel(label string, tx uint64) (string, bool) {
	if tx == 0 || tx > 9_999_999_999 {
		return "", false
	}
	l := "ver" + strconv.FormatUint(tx, 10) + "--" + label
	return l, len(l) <= 63
}

// cleanSegment: ni vacío, ni «.», «..» u otro nombre que empiece por punto (salvo .well-known), ni separadores o controles.
func cleanSegment(s string) bool {
	if s == "" || s[0] == '.' && s != ".well-known" {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' || r == '/' })
}

var errFolderShape = idioma.NuevoError(textos.ComunidadDominioCarpetaForma)

// errFolderLong es una carpeta de más de MaxFolder caracteres; lleva su mensaje en los dos idiomas.
type errFolderLong struct{}

func (e errFolderLong) Error() string {
	return e.Mensaje(idioma.Con(context.Background(), string(idioma.ES)))
}

func (errFolderLong) Mensaje(ctx context.Context) string {
	return textos.ComunidadDominioCarpetaLarga.T(ctx, MaxFolder)
}

// CleanFolder deja la carpeta publicada en la forma en que se guarda («» es la raíz del tronco).
func CleanFolder(s string) (string, error) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" {
		return "", nil
	}
	if len(s) > MaxFolder {
		return "", errFolderLong{}
	}
	for _, seg := range strings.Split(s, "/") {
		if !cleanSegment(seg) {
			return "", errFolderShape
		}
	}
	return s, nil
}

// FilePath es el archivo del tronco que pide urlPath (ya descodificada) dentro de folder. Una ruta que acaba en «/» pide su
// index.html. false: la ruta no se admite.
func FilePath(folder, urlPath string) (string, bool) {
	if len(urlPath) > maxURLPath {
		return "", false
	}
	rel, ok := strings.CutPrefix(urlPath, "/")
	if !ok {
		return "", false
	}
	dir := rel == "" || strings.HasSuffix(rel, "/")
	rel = strings.TrimSuffix(rel, "/")
	if rel != "" {
		for _, seg := range strings.Split(rel, "/") {
			if !cleanSegment(seg) {
				return "", false
			}
		}
	}
	if dir {
		rel = path.Join(rel, "index.html")
	}
	return path.Join(folder, rel), true
}

// LocalPath dice si p sirve como destino dentro del mismo sitio: una ruta, nunca otra dirección.
func LocalPath(p string) bool {
	if len(p) > maxURLPath || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return false
	}
	return !strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' })
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json", ".map": "application/json", ".webmanifest": "application/manifest+json",
	".xml": "application/xml", ".rss": "application/rss+xml", ".atom": "application/atom+xml",
	".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".wasm": "application/wasm", ".pdf": "application/pdf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
}

// ContentType sale de la extensión, con una tabla propia: la del sistema cambia de una máquina a otra. Lo que no está se
// descarga.
func ContentType(name string) string {
	if t, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}
