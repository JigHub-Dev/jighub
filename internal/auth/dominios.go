package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// ErrDomainNotAllowed: la instalación solo admite altas por cuenta propia con correos de ciertos dominios.
var ErrDomainNotAllowed = errors.New("aquí solo se puede crear una cuenta con el correo de los dominios admitidos: entra con ese correo o pide una invitación a quien administra")

// signupDomainOK dice si ese correo puede abrir una cuenta por su cuenta. Con SignupDomains (JIGHUB_SIGNUP_DOMAINS) hace falta
// una dirección demostrada de uno de esos dominios, tal cual (un subdominio se declara aparte). No toca a quien entra invitado
// por quien administra, ni las cuentas que crea SSO o SCIM, ni a la primera cuenta.
func (s *Service) signupDomainOK(email string, proven bool) bool {
	if len(s.SignupDomains) == 0 {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	return proven && at > 0 && slices.Contains(s.SignupDomains, strings.ToLower(email[at+1:]))
}

// policyNow es el modo de registro que rige: el configurado, o el más cerrado que haya puesto la administración
// (accounts.SetSignupRules). Si no se puede leer, cerrado.
func (s *Service) policyNow(ctx context.Context, q store.Querier, configured string) string {
	r, err := accounts.ReadSignupRules(ctx, q)
	if err != nil {
		slog.ErrorContext(ctx, "puerta: no se pudo leer el cierre de altas; se toma como cerrado", "error", err)
		return SignupClosed
	}
	return accounts.StricterPolicy(configured, r.Policy)
}

// admitted es signupDomainOK más los dominios que la administración haya limitado o bloqueado.
func (s *Service) admitted(ctx context.Context, q store.Querier, email string, proven bool) error {
	if !s.signupDomainOK(email, proven) {
		return ErrDomainNotAllowed
	}
	r, err := accounts.ReadSignupRules(ctx, q)
	if err != nil {
		return err
	}
	at := strings.LastIndexByte(email, '@')
	domain := strings.ToLower(email[at+1:])
	if len(r.Domains) > 0 && !(proven && at > 0 && slices.Contains(r.Domains, domain)) {
		return ErrDomainNotAllowed
	}
	if at > 0 && accounts.DomainBlocked(domain, r.Blocked) {
		return ErrDomainNotAllowed
	}
	return nil
}
