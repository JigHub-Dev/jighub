package auth

import (
	"errors"
	"slices"
	"strings"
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
