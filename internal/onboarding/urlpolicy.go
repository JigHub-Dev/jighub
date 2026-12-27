package onboarding

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"

	"jighub/internal/netguard"
	"jighub/internal/textos"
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
		return nil, invalidB(textos.EntregaCFaltaLaDireccion)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, invalidB(textos.EntregaCDireccionIlegible)
	}
	switch {
	case u.Scheme == "https", u.Scheme == "http" && p.AllowHTTP:
	case u.Scheme == "http":
		return nil, invalidB(textos.EntregaCSoloHttps)
	default:
		return nil, invalidB(textos.EntregaCHttpsOSsh)
	}
	if u.User != nil {
		return nil, invalidB(textos.EntregaCSinUsuarioEnLaDireccion)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, invalidB(textos.EntregaCSinConsultaEnLaDireccion)
	}
	if strings.Trim(u.Path, "/") == "" {
		return nil, invalidB(textos.EntregaCFaltaElRepositorio)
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
		return nil, invalidEntregaB(func(ctx context.Context) string { return textos.EntregaCMaquinaNoEncontrada.T(ctx, host) })
	}
	return ips, nil
}

func internalHost(host string) error {
	return invalidEntregaB(func(ctx context.Context) string { return textos.EntregaCMaquinaInterna.T(ctx, host) })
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
