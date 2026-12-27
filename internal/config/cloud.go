package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// devDatabaseURL es la base de desarrollo local que se usa cuando JIGHUB_DATABASE_URL no está definida.
const devDatabaseURL = "postgres://jighub:jighub_dev@127.0.0.1:5432/jighub_dev?sslmode=disable"

// defaultAPIOrgPerMinute es el tope de peticiones por minuto a /api/v1 que suman todos los tokens de una organización en cloud.
const defaultAPIOrgPerMinute = 3000

// defaultAccessCodes es el techo diario de códigos por correo: la nube envía con un cupo corto compartido con los avisos.
func defaultAccessCodes(mode Mode) int64 {
	if mode == ModeCloud {
		return 40
	}
	return 0
}

// validateCloud son los requisitos que solo tiene el modo cloud: varias empresas comparten la instalación, así que lo que en
// una instalación propia es una comodidad (claves en un archivo, http, redes privadas) aquí no se admite. Devuelve todos los
// incumplimientos juntos para arreglarlos de una vez. Lo que depende de la base (rol, RLS) lo comprueba db.VerifyCloud.
func (c Config) validateCloud() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if c.DatabaseURL == devDatabaseURL {
		bad("define JIGHUB_DATABASE_URL con un rol de PostgreSQL sin superusuario ni BYPASSRLS (la base de desarrollo no vale)") // idioma: no
	}
	if k, err := base64.StdEncoding.DecodeString(c.SecretKey); err != nil || len(k) != 32 {
		bad("define JIGHUB_SECRET_KEY con 32 bytes en base64 (openssl rand -base64 32): en cloud no se crea un archivo secret.key") // idioma: no
	}
	loopback := loopbackURL(c.BaseURL)
	if c.Dev && !loopback {
		bad("JIGHUB_DEV=1 en cloud solo vale con JIGHUB_BASE_URL en localhost") // idioma: no
	}
	if !strings.HasPrefix(c.BaseURL, "https://") && !(c.Dev && loopback) {
		bad("JIGHUB_BASE_URL debe ser https:// (http solo con JIGHUB_DEV=1 en localhost)") // idioma: no
	}
	if c.SyncAll {
		bad("JIGHUB_SYNC_ALL_PROJECTS debe ser false: registraría en la organización de la instalación los proyectos de los clientes") // idioma: no
	}
	if c.Signup == "open" && !c.GitHub.Enabled() && !c.Google.Enabled() && !c.SMTP {
		bad("JIGHUB_SIGNUP=open necesita una forma de crear cuentas: JIGHUB_GITHUB_CLIENT_ID/SECRET, JIGHUB_GOOGLE_CLIENT_ID/SECRET o el correo (JIGHUB_SMTP_ADDR y JIGHUB_SMTP_FROM)") // idioma: no
	}
	for _, f := range []struct {
		on   bool
		name string
	}{
		{c.WebhooksAllowPrivate, "JIGHUB_WEBHOOKS_ALLOW_PRIVATE"},
		{c.SSOAllowPrivate, "JIGHUB_SSO_ALLOW_PRIVATE"},
		{c.ImportAllowPrivate, "JIGHUB_IMPORT_ALLOW_PRIVATE"},
		{c.ImportAllowHTTP, "JIGHUB_IMPORT_ALLOW_HTTP"},
	} {
		if f.on {
			bad("%s no se admite en cloud: un cliente podría alcanzar la red interna del servidor", f.name) // idioma: no
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("JIGHUB_MODE=cloud no puede arrancar:\n%w", errors.Join(errs...)) // idioma: no
}

// HostLocal dice si ese nombre o IP (sin puerto ni corchetes) es la propia máquina: localhost y *.localhost, con las mayúsculas
// que sean y con o sin punto final, las IP de loopback y las no especificadas (0.0.0.0, ::).
func HostLocal(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// loopbackURL dice si la dirección es de la propia máquina.
func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && HostLocal(u.Hostname())
}
