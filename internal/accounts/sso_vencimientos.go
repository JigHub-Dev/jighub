package accounts

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Lo que caduca de una conexión SSO: el secreto del cliente OIDC, los certificados del proveedor SAML y el del SP. Se ve en
// Seguridad y por la API; el aviso a las dueñas lo manda internal/caducidad.

// SSOExpiryNotice es con cuánta antelación se avisa: en Seguridad y, por internal/caducidad, en el aviso.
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
func (e SSOExpiry) What() string { return e.whatIn(enEspanol) }

func (e SSOExpiry) whatIn(ctx context.Context) string {
	switch e.Kind {
	case SSOExpiresSecret:
		return textos.OrgHVenceSecreto.T(ctx)
	case SSOExpiresIDPCert:
		return textos.OrgHVenceCertProveedor.T(ctx)
	}
	return textos.OrgHVenceCertSP.T(ctx)
}

// Text es la frase del aviso, con lo que hay que hacer.
func (e SSOExpiry) Text() string { return e.TextIn(enEspanol) }

// TextIn es Text en el idioma de ctx.
func (e SSOExpiry) TextIn(ctx context.Context) string {
	phrase := textos.OrgHVenceCaduca
	if e.Expired {
		phrase = textos.OrgHVenceCaduco
	}
	fix := textos.OrgHVenceArregloSP
	switch e.Kind {
	case SSOExpiresSecret:
		fix = textos.OrgHVenceArregloSecreto
	case SSOExpiresIDPCert:
		fix = textos.OrgHVenceArregloProveedor
	}
	day := e.At.UTC().Format("02/01/2006")
	if idioma.Actual(ctx) != idioma.ES {
		day = idioma.Dia(ctx, e.At.UTC())
	}
	return phrase.T(ctx, capitalize(e.whatIn(ctx)), day) + fix.T(ctx)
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
		return pgtype.Timestamptz{}, errFijo(KindInvalid, textos.OrgHVenceFechaNoValida)
	}
	return pgtype.Timestamptz{Time: at, Valid: true}, nil
}
