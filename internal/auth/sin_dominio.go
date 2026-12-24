package auth

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Una empresa en su red puede publicar jighub en una dirección IP. WebAuthn pide un nombre de dominio como Relying Party,
// así que ahí no hay passkeys: jighub solo arranca si hay un proveedor o un SSO con el que entrar (CheckWayIn). Ninguna
// comprobación se relaja: quien tenga passkeys de antes sigue teniendo que confirmar con ellas, o entrar por un enlace.

// ErrSinPasskeys es lo que lee la persona que intenta usar una passkey en una instalación así.
var ErrSinPasskeys = errors.New("las passkeys necesitan un nombre de dominio y aquí se entra por una dirección IP: pide un enlace de entrada a quien administra esta instalación, o entra con SSO o con un proveedor si los hay")

// AvisoSinPasskeys es lo que se le dice a quien administra, al arrancar y en «jighub admin comprobar».
const AvisoSinPasskeys = "la dirección pública es una IP: no hay passkeys (WebAuthn pide un nombre de dominio). Se entra con GitHub o SSO, y con los enlaces de «jighub admin crear-dueno» y «jighub admin enlace <usuario>»; jig, jh, la API y los tokens funcionan igual. Un nombre (equipo.local o un dominio interno) las recupera"

// ErrSinFormaDeEntrar es por lo que jighub no arranca con una IP y sin proveedor.
var ErrSinFormaDeEntrar = errors.New("la dirección pública (JIGHUB_BASE_URL) es una IP y no hay ningún proveedor para entrar: sin passkeys nadie podría. Dos salidas: pon un nombre (por ejemplo https://equipo.local o un dominio interno) o configura un proveedor (GitHub: JIGHUB_GITHUB_CLIENT_ID y JIGHUB_GITHUB_CLIENT_SECRET; Google no admite direcciones IP)")

// ssoLookup es lo que CheckWayIn pregunta a la base.
type ssoLookup interface {
	AnyActiveSSOConnection(ctx context.Context, adminOnly bool) (bool, error)
}

// CheckWayIn devuelve ErrSinFormaDeEntrar si la dirección es una IP y no hay GitHub, ni un SSO activo, ni Google en la IP
// local: como dirección de retorno Google no admite ninguna otra IP. adminSSOOnly: en la nube solo cuenta el SSO que puso
// quien administra.
func CheckWayIn(ctx context.Context, q ssoLookup, baseURL string, github, google, adminSSOOnly bool) error {
	if !IPAddress(baseURL) || github || google && loopbackIP(baseURL) {
		return nil
	}
	sso, err := q.AnyActiveSSOConnection(ctx, adminSSOOnly)
	if err != nil {
		return err
	}
	if !sso {
		return ErrSinFormaDeEntrar
	}
	return nil
}

// IPAddress dice si la dirección pública es una IP y no un nombre.
func IPAddress(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	_, err = netip.ParseAddr(u.Hostname())
	return err == nil
}

// loopbackIP dice si la dirección es la IP de la propia máquina.
func loopbackIP(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	a, err := netip.ParseAddr(u.Hostname())
	return err == nil && a.IsLoopback()
}

// Passkeys dice si en esta instalación se pueden usar.
func (s *Service) Passkeys() bool {
	_, off := s.wa.(sinPasskeys)
	return !off
}

// relyingParty es lo que se usa de *webauthn.WebAuthn.
type relyingParty interface {
	BeginRegistration(webauthn.User, ...webauthn.RegistrationOption) (*protocol.CredentialCreation, *webauthn.SessionData, error)
	FinishRegistration(webauthn.User, webauthn.SessionData, *http.Request) (*webauthn.Credential, error)
	BeginLogin(webauthn.User, ...webauthn.LoginOption) (*protocol.CredentialAssertion, *webauthn.SessionData, error)
	BeginDiscoverableLogin(...webauthn.LoginOption) (*protocol.CredentialAssertion, *webauthn.SessionData, error)
	FinishLogin(webauthn.User, webauthn.SessionData, *http.Request) (*webauthn.Credential, error)
	FinishPasskeyLogin(webauthn.DiscoverableUserHandler, webauthn.SessionData, *http.Request) (webauthn.User, *webauthn.Credential, error)
}

// sinPasskeys ocupa el sitio del Relying Party cuando no puede haberlo: todo contesta ErrSinPasskeys.
type sinPasskeys struct{}

func (sinPasskeys) BeginRegistration(webauthn.User, ...webauthn.RegistrationOption) (*protocol.CredentialCreation, *webauthn.SessionData, error) {
	return nil, nil, ErrSinPasskeys
}

func (sinPasskeys) FinishRegistration(webauthn.User, webauthn.SessionData, *http.Request) (*webauthn.Credential, error) {
	return nil, ErrSinPasskeys
}

func (sinPasskeys) BeginLogin(webauthn.User, ...webauthn.LoginOption) (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	return nil, nil, ErrSinPasskeys
}

func (sinPasskeys) BeginDiscoverableLogin(...webauthn.LoginOption) (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	return nil, nil, ErrSinPasskeys
}

func (sinPasskeys) FinishLogin(webauthn.User, webauthn.SessionData, *http.Request) (*webauthn.Credential, error) {
	return nil, ErrSinPasskeys
}

func (sinPasskeys) FinishPasskeyLogin(webauthn.DiscoverableUserHandler, webauthn.SessionData, *http.Request) (webauthn.User, *webauthn.Credential, error) {
	return nil, nil, ErrSinPasskeys
}
