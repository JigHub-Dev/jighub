package onboarding

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/netguard"
	"jighub/internal/textos"
)

// Direcciones ssh (docs/PROYECTOS.md): `ssh://[usuario@]host[:puerto]/ruta` y la forma scp `usuario@host:ruta`. Todo lo que sale de
// aquí termina en la línea de órdenes de ssh, así que cada parte se acepta por lista blanca.

var (
	scpRe     = regexp.MustCompile(`^([^/@:]+)@(\[[0-9A-Fa-f:.]+\]|[^/:@\[\]]+):(.+)$`)
	sshUserRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	sshHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	sshPathRe = regexp.MustCompile(`^/[A-Za-z0-9._~+@/-]{1,400}$`)
)

// homePrefix marca en la ruta una dirección scp relativa: `git@host:org/repo` es `ssh://git@host/~/org/repo`.
const homePrefix = "/~/"

// IsSSH dice si el texto pide conectar por ssh.
func IsSSH(raw string) bool {
	raw = strings.TrimSpace(raw)
	return strings.HasPrefix(strings.ToLower(raw), "ssh://") || (!strings.Contains(raw, "://") && scpRe.MatchString(raw))
}

// CheckGit valida la dirección de un repositorio del que se va a traer código: https como Check, o ssh.
func (p Policy) CheckGit(ctx context.Context, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !IsSSH(raw) {
		return p.Check(ctx, raw)
	}
	bad := invalidB(textos.EntregaDBadSSH)
	var user, host, port, path string
	if m := scpRe.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") {
		user, host, path = m[1], strings.Trim(m[2], "[]"), m[3]
		if !strings.HasPrefix(path, "/") {
			path = homePrefix + path
		}
	} else {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return nil, bad
		}
		if _, has := u.User.Password(); has {
			return nil, invalidB(textos.EntregaDSSHPassword)
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return nil, invalidB(textos.EntregaDSSHQuery)
		}
		if u.User != nil {
			if user = u.User.Username(); user == "" {
				return nil, bad
			}
		} else {
			user = "git"
		}
		host, port, path = u.Hostname(), u.Port(), u.Path
	}
	host = strings.ToLower(host)
	if !sshUserRe.MatchString(user) || (!sshHostRe.MatchString(host) && net.ParseIP(host) == nil) {
		return nil, bad
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, bad
		}
		if port == "22" {
			port = ""
		}
	}
	path = strings.TrimRight(path, "/")
	if !sshPathRe.MatchString(path) || path == "/~" {
		return nil, invalidB(textos.EntregaDSSHPath)
	}
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, "-") {
			return nil, invalidB(textos.EntregaDSSHDash)
		}
	}
	if _, err := p.pinIP(ctx, host); err != nil {
		return nil, err
	}
	hp := host
	if strings.Contains(host, ":") {
		hp = "[" + host + "]"
	}
	if port != "" {
		hp += ":" + port
	}
	return &url.URL{Scheme: "ssh", User: url.User(user), Host: hp, Path: path}, nil
}

// pinIP resuelve la máquina, comprueba todas sus direcciones y devuelve la que usará ssh, para que no cambie entre la comprobación y la
// conexión (git abre ssh por su cuenta, sin el proxy de netguard).
func (p Policy) pinIP(ctx context.Context, host string) (net.IP, error) {
	ips, err := p.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var pick net.IP
	for _, ip := range ips {
		if !netguard.Allowed(ip, p.AllowPrivate) {
			return nil, internalHost(host)
		}
		if pick == nil || (pick.To4() == nil && ip.To4() != nil) {
			pick = ip
		}
	}
	return pick, nil
}

// Remote es la dirección tal como se guarda, se muestra y se le pasa a git: una que entró en forma scp vuelve a salir así, porque su
// ruta es relativa a la carpeta del usuario del servidor.
func Remote(u *url.URL) string {
	if u.Scheme == "ssh" && u.Port() == "" && strings.HasPrefix(u.Path, homePrefix) {
		host := u.Hostname()
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return u.User.Username() + "@" + host + ":" + strings.TrimPrefix(u.Path, homePrefix)
	}
	return u.String()
}

// DeployKeyPlace dice dónde se pega la clave pública en el servidor de esa dirección.
func DeployKeyPlace(raw string) (label, href string) {
	return DeployKeyPlaceIn(textos.EntregaAES(), raw)
}

// DeployKeyPlaceIn es DeployKeyPlace en el idioma de ctx.
func DeployKeyPlaceIn(ctx context.Context, raw string) (label, href string) {
	var host, path string
	if m := scpRe.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") {
		host, path = m[2], m[3]
	} else if u, err := url.Parse(raw); err == nil {
		host, path = u.Hostname(), u.Path
	}
	path = strings.TrimSuffix(strings.Trim(strings.TrimPrefix(path, homePrefix), "/"), ".git")
	switch host = strings.ToLower(host); {
	case host == "github.com" || host == "ssh.github.com":
		return textos.EntregaDKeyGitHub.T(ctx), "https://github.com/" + path + "/settings/keys/new"
	case strings.Contains(host, "gitlab"):
		return textos.EntregaDKeyGitLab.T(ctx), "https://" + host + "/" + path + "/-/settings/repository"
	}
	return textos.EntregaDKeyOther.T(ctx), ""
}
