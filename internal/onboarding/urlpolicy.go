package onboarding

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"

	"jighub/internal/netguard"
)

// Policy dice qué direcciones de repositorio acepta jighub. Por defecto solo https a máquinas públicas: el servidor hace la conexión,
// así que aceptar cualquier cosa lo volvería un puente hacia la red interna (SSRF).
type Policy struct {
	AllowHTTP    bool // admite http:// (pruebas y redes internas)
	AllowPrivate bool // admite máquinas de la red privada o del propio servidor (un GitLab interno)
	// Lookup resuelve un nombre; por defecto el del sistema. Las pruebas lo cambian.
	Lookup func(ctx context.Context, host string) ([]net.IP, error)
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@+-]{0,99}$`)

// ValidBranch dice si el texto sirve como nombre de rama (sin empezar por «-», que git leería como opción).
func ValidBranch(b string) bool {
	return b == "" || (branchRe.MatchString(b) && !strings.Contains(b, ".."))
}

// Check valida la dirección y la devuelve normalizada (sin barra ni consulta final).
func (p Policy) Check(ctx context.Context, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, invalid("Falta la dirección del repositorio.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, invalid("Esa dirección no se entiende. Pega la del repositorio, por ejemplo https://github.com/organizacion/proyecto.")
	}
	switch {
	case u.Scheme == "https", u.Scheme == "http" && p.AllowHTTP:
	case u.Scheme == "http":
		return nil, invalid("Solo se importa por https: http envía el contenido y el token sin cifrar.")
	default:
		return nil, invalid("Usa una dirección https o ssh del repositorio.")
	}
	if u.User != nil {
		return nil, invalid("No pegues usuario ni contraseña en la dirección: pon el token en su campo, donde se guarda cifrado y se borra al terminar.")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, invalid("La dirección del repositorio no lleva «?» ni «#».")
	}
	if strings.Trim(u.Path, "/") == "" {
		return nil, invalid("Falta el repositorio: la dirección es como https://github.com/organizacion/proyecto.")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !p.AllowPrivate {
		if err := p.checkHost(ctx, u.Hostname()); err != nil {
			return nil, err
		}
	}
	return u, nil
}

func (p Policy) lookup(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	lookup := p.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, h string) ([]net.IP, error) {
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, h)
			out := make([]net.IP, 0, len(addrs))
			for _, a := range addrs {
				out = append(out, a.IP)
			}
			return out, err
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, invalid("No encontramos la máquina «%s». Revisa la dirección.", host)
	}
	return ips, nil
}

func internalHost(host string) error {
	return invalid("«%s» es una máquina de red interna. Esta instalación solo importa de direcciones públicas (el administrador puede abrirlo con JIGHUB_IMPORT_ALLOW_PRIVATE).", host)
}

func (p Policy) checkHost(ctx context.Context, host string) error {
	ips, err := p.lookup(ctx, host)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if netguard.Internal(ip) {
			return internalHost(host)
		}
	}
	return nil
}

// basicUser es el usuario que acompaña a un token de acceso en cada proveedor: el token es la contraseña.
func basicUser(host string) string {
	h := strings.ToLower(host)
	switch {
	case strings.Contains(h, "gitlab"):
		return "oauth2"
	case h == "bitbucket.org":
		return "x-token-auth"
	}
	return "x-access-token"
}

// NameFromURL propone un nombre de proyecto con el último tramo de la dirección («…/organizacion/proyecto.git» → «proyecto»).
func NameFromURL(u *url.URL) string {
	last := u.Path[strings.LastIndex(u.Path, "/")+1:]
	return Suggest(strings.TrimSuffix(last, ".git"))
}
