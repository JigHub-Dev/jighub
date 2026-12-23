package accounts

import (
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/sso"
	"jighub/internal/store"
)

// Lo que caduca de una conexión SSO: el secreto del cliente OIDC, los certificados del proveedor SAML y el del SP. Se ve en
// Seguridad y por la API; el aviso a las dueñas lo manda internal/caducidad.

// SSOExpiryNotice es con cuánta antelación se avisa. La consulta de internal/caducidad usa el mismo plazo.
const SSOExpiryNotice = 30 * 24 * time.Hour

const (
	SSOExpiresSecret  = "secreto-cliente"
	SSOExpiresIDPCert = "certificado-proveedor"
	SSOExpiresSPCert  = "certificado-sp"
)

// SSOExpiry es una fecha que rompe la entrada cuando llega.
type SSOExpiry struct {
	Kind    string
	At      time.Time
	Expired bool
	Soon    bool // dentro del plazo de aviso
}

// What nombra lo que caduca.
func (e SSOExpiry) What() string {
	switch e.Kind {
	case SSOExpiresSecret:
		return "el secreto del cliente"
	case SSOExpiresIDPCert:
		return "el certificado de firma del proveedor"
	}
	return "el certificado del SP"
}

// Text es la frase del aviso, con lo que hay que hacer.
func (e SSOExpiry) Text() string {
	verb := "caduca el "
	if e.Expired {
		verb = "caducó el "
	}
	fix := "Prepara y activa un certificado nuevo abajo."
	switch e.Kind {
	case SSOExpiresSecret:
		fix = "Crea otro en tu proveedor, pégalo en la conexión y actualiza la fecha."
	case SSOExpiresIDPCert:
		fix = "Pega el certificado nuevo de tu proveedor o vuelve a leer sus metadatos."
	}
	return capitalize(e.What()) + " " + verb + e.At.UTC().Format("02/01/2006") + ". " + fix
}

// SSOExpiries da las fechas conocidas de la conexión, la más próxima primero.
func SSOExpiries(conn store.SsoConnection, now time.Time) []SSOExpiry {
	var out []SSOExpiry
	add := func(kind string, at time.Time) {
		if at.IsZero() {
			return
		}
		expired := !at.After(now)
		out = append(out, SSOExpiry{Kind: kind, At: at, Expired: expired, Soon: !expired && !at.After(now.Add(SSOExpiryNotice))})
	}
	if conn.Protocol == "saml" {
		idp := conn.SamlIdpCertExpires.Time
		if !conn.SamlIdpCertExpires.Valid { // conexión guardada antes de apuntar la fecha: se lee de los certificados
			var certs []sso.IDPCert
			for _, b := range conn.SamlIdpCerts {
				if c, _, err := sso.ParseCert(b); err == nil {
					certs = append(certs, c)
				}
			}
			idp = latestExpiry(certs)
		}
		add(SSOExpiresIDPCert, idp)
		if conn.SamlSpCertExpires.Valid {
			add(SSOExpiresSPCert, conn.SamlSpCertExpires.Time)
		}
	} else if conn.ClientSecretExpires.Valid {
		add(SSOExpiresSecret, conn.ClientSecretExpires.Time)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// latestExpiry es el vencimiento más tardío: mientras quede un certificado vigente, las firmas se comprueban.
func latestExpiry(certs []sso.IDPCert) time.Time {
	var last time.Time
	for _, c := range certs {
		if c.NotAfter.After(last) {
			last = c.NotAfter
		}
	}
	return last
}

// ParseSecretExpiry lee la fecha (AAAA-MM-DD) en que caduca el secreto; vacía, no se sabe.
func ParseSecretExpiry(s string, now time.Time) (pgtype.Timestamptz, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return pgtype.Timestamptz{}, nil
	}
	at, err := time.Parse("2006-01-02", s)
	if err != nil || at.Year() < 2000 || at.After(now.AddDate(10, 0, 0)) {
		return pgtype.Timestamptz{}, invalid("La fecha en que caduca el secreto no es válida (como mucho, dentro de diez años).")
	}
	return pgtype.Timestamptz{Time: at, Valid: true}, nil
}
