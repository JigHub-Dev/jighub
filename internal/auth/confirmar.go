package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// «Confirma que eres tú» antes de un cambio sensible (docs/CUENTAS-Y-PERMISOS.md). La confirmación vive en la sesión
// (sessions.confirmed_at y confirmed_method), vale ConfirmTTL y se hace con lo más fuerte que tenga la cuenta: passkey,
// si no TOTP, si no volver a entrar por su proveedor. jighub no tiene contraseñas. Las pantallas están en internal/web
// (confirmar.go).

// ConfirmTTL es lo que vale una confirmación.
const ConfirmTTL = 2 * time.Hour

// Proof es con qué se demostró la identidad.
type Proof string

const (
	ProofNone     Proof = ""
	ProofProvider Proof = "proveedor" // GitHub, Google o el SSO de una organización
	ProofTOTP     Proof = "totp"      // código de la app o de recuperación
	ProofPasskey  Proof = "passkey"   // con verificación de usuario
	// ProofRecovery es el enlace de `jighub admin enlace`: exige una terminal en el servidor y es la salida de quien perdió su
	// factor más fuerte, así que vale por cualquiera.
	ProofRecovery Proof = "recuperacion"
)

func (p Proof) rank() int {
	switch p {
	case ProofProvider:
		return 1
	case ProofTOTP:
		return 2
	case ProofPasskey:
		return 3
	case ProofRecovery:
		return 4
	}
	return 0
}

// Satisfies dice si p basta para una cuenta que exige required. ProofNone como exigencia es una cuenta que todavía no tiene
// ningún factor: le vale cualquier prueba, pero Confirmed pide igualmente que sea reciente.
func (p Proof) Satisfies(required Proof) bool {
	return required == ProofNone || p.rank() >= required.rank()
}

// ErrWeakerProof se devuelve al intentar confirmar con algo más débil que lo que tiene la cuenta.
var ErrWeakerProof = idioma.NuevoError(textos.CuentasEntrarPruebaDebil)

func requiredProof(ctx context.Context, q store.Querier, user uuid.UUID) (Proof, error) {
	if n, err := q.CountPasskeys(ctx, user); err != nil {
		return ProofNone, err
	} else if n > 0 {
		return ProofPasskey, nil
	}
	if has, err := q.HasConfirmedTOTP(ctx, user); err != nil {
		return ProofNone, err
	} else if has {
		return ProofTOTP, nil
	}
	ids, err := q.ListIdentities(ctx, user)
	if err != nil || len(ids) == 0 {
		return ProofNone, err
	}
	return ProofProvider, nil
}

// RequiredProof es lo mínimo con lo que la cuenta puede confirmar.
func (s *Service) RequiredProof(ctx context.Context, user uuid.UUID) (Proof, error) {
	return requiredProof(ctx, s.q, user)
}

// Confirmed dice si la sesión del token se confirmó hace menos de ConfirmTTL con algo que todavía baste. Es la única
// comprobación que hacen las acciones sensibles. Una cuenta sin ningún factor solo pasa mientras dura la confirmación con la
// que abrió la sesión (el enlace de recuperación): así añade el primero nada más entrar.
func (s *Service) Confirmed(ctx context.Context, user uuid.UUID, token string) (bool, error) {
	required, err := s.RequiredProof(ctx, user)
	if err != nil {
		return false, err
	}
	row, err := s.q.GetSessionConfirmation(ctx, store.GetSessionConfirmationParams{TokenHash: hash(token), UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return row.ConfirmedAt.Valid && s.now().Sub(row.ConfirmedAt.Time) < ConfirmTTL && Proof(row.ConfirmedMethod).Satisfies(required), nil
}

// Confirm anota en la sesión que su dueña acaba de demostrar quién es. Quien llama ya verificó la prueba; aquí se
// rechaza la que sea más débil que lo que tiene la cuenta. La sesión cambia de token: quien llama entrega el nuevo en la
// cookie y el anterior deja de valer.
func (s *Service) Confirm(ctx context.Context, u store.User, token string, proof Proof, ip string) (string, error) {
	required, err := s.RequiredProof(ctx, u.ID)
	if err != nil {
		return "", err
	}
	if !proof.Satisfies(required) {
		s.ConfirmFailed(ctx, u, proof, "método más débil que el de la cuenta", ip) // idioma: no
		return "", ErrWeakerProof
	}
	next, err := newSessionToken()
	if err != nil {
		return "", err
	}
	n, err := s.q.ConfirmAndRotateSession(ctx, store.ConfirmAndRotateSessionParams{
		NewTokenHash: hash(next), ConfirmedAt: ts(s.now()), ConfirmedMethod: string(proof), TokenHash: hash(token), UserID: u.ID,
	})
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", errSessionGone
	}
	audit.New(s.q).Log(ctx, audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.Confirmed, ResourceKind: "user", ResourceID: u.Handle, IP: ip,
		Detail: map[string]any{"método": string(proof)}}) // idioma: no
	return next, nil
}

// ConfirmFailed audita un intento de confirmación que no valió.
func (s *Service) ConfirmFailed(ctx context.Context, u store.User, proof Proof, why, ip string) {
	audit.New(s.q).Log(ctx, audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.ConfirmFailed, ResourceKind: "user", ResourceID: u.Handle, Result: audit.Denied, IP: ip,
		Detail: map[string]any{"método": string(proof), "motivo": why}}) // idioma: no
}

// RaiseConfirmation se llama al dar de alta un factor dentro de una sesión ya confirmada: la persona acaba de usarlo, así
// que la confirmación pasa a ser de ese factor (sin alargarla) y no se le pide al instante siguiente.
func (s *Service) RaiseConfirmation(ctx context.Context, user uuid.UUID, token string, proof Proof) error {
	required, err := s.RequiredProof(ctx, user)
	if err != nil || !proof.Satisfies(required) {
		return err
	}
	return s.q.RaiseSessionConfirmation(ctx, store.RaiseSessionConfirmationParams{TokenHash: hash(token), UserID: user, ConfirmedMethod: string(proof), ConfirmedAt: ts(s.now().Add(-ConfirmTTL))})
}

// reauthSkew tolera la diferencia de reloj con el proveedor al comprobar cuándo identificó a la persona.
const reauthSkew = 2 * time.Minute

// ProviderConfirm es lo que guarda la ceremonia de una confirmación que pasa por un proveedor de identidad.
type ProviderConfirm struct {
	Session []byte    `json:"session"` // hash de la sesión web que la pidió
	Subject string    `json:"subject"` // tiene que volver la MISMA identidad
	Since   time.Time `json:"since"`
	Return  string    `json:"return"` // a dónde vuelve la persona en jighub
	// Fresh: el protocolo permite exigir que la persona se identifique ahora (OIDC max_age, SAML ForceAuthn), así que se
	// comprueba cuándo dice el proveedor que lo hizo. GitHub y Google no lo permiten.
	Fresh bool `json:"fresh,omitempty"`
}

// NewProviderConfirm arma lo que hay que guardar antes de mandar a la persona a su proveedor.
func (s *Service) NewProviderConfirm(token, subject, returnTo string, fresh bool) *ProviderConfirm {
	return &ProviderConfirm{Session: hash(token), Subject: subject, Since: s.now(), Return: returnTo, Fresh: fresh}
}

var errSessionGone = idioma.NuevoError(textos.CuentasEntrarSesionPerdida)

// ErrProviderConfirm envuelve el motivo por el que la vuelta del proveedor no confirma nada.
var ErrProviderConfirm = errors.New(textos.CuentasEntrarNoConfirmado.En(idioma.ES))

// providerConfirmError es ErrProviderConfirm con su motivo. No tiene Texto(): se escribe entero con Mensaje.
type providerConfirmError struct{ why idioma.Texto }

func (e providerConfirmError) Error() string { return e.Mensaje(enEspanol) }
func (e providerConfirmError) Unwrap() error { return ErrProviderConfirm }

// Mensaje es el error en el idioma de ctx.
func (e providerConfirmError) Mensaje(ctx context.Context) string {
	return textos.CuentasEntrarNoConfirmado.T(ctx) + ": " + e.why.T(ctx)
}

// FinishProviderConfirm confirma la sesión si el proveedor devolvió a la misma persona y, donde se puede exigir, acaba de
// identificarla. Quien llama ya verificó la respuesta del proveedor.
func (s *Service) FinishProviderConfirm(ctx context.Context, u store.User, token string, pc ProviderConfirm, subject string, authTime time.Time, ip string) (string, error) {
	reject := func(why idioma.Texto) (string, error) {
		s.ConfirmFailed(ctx, u, ProofProvider, why.En(idioma.ES), ip)
		return "", providerConfirmError{why}
	}
	switch {
	case string(pc.Session) != string(hash(token)):
		return reject(textos.CuentasEntrarConfirmacionOtra)
	case subject == "" || subject != pc.Subject:
		return reject(textos.CuentasEntrarOtraIdentidad)
	case pc.Fresh && (authTime.IsZero() || authTime.Before(pc.Since.Add(-reauthSkew))):
		return reject(textos.CuentasEntrarNoReidentificado)
	}
	return s.Confirm(ctx, u, token, ProofProvider, ip)
}

type confirmData struct {
	Session webauthn.SessionData `json:"session"`
	Bound   []byte               `json:"bound"` // hash de la sesión web que pidió confirmar
}

// BeginConfirmPasskey pide una de las passkeys de la cuenta, con verificación de usuario.
func (s *Service) BeginConfirmPasskey(ctx context.Context, user uuid.UUID, token string) (uuid.UUID, *protocol.CredentialAssertion, error) {
	u, err := s.loadUser(ctx, user)
	if err != nil {
		return uuid.Nil, nil, err
	}
	assertion, session, err := s.wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(confirmData{Session: *session, Bound: hash(token)})
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "confirmar", UserID: &user, Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, assertion, err
}

// FinishConfirmPasskey valida la passkey y confirma la sesión que empezó la ceremonia. Devuelve su token nuevo.
func (s *Service) FinishConfirmPasskey(ctx context.Context, ceremony uuid.UUID, u store.User, token, ip string, r *http.Request) (string, error) {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "confirmar"})
	if err != nil || row.UserID == nil || *row.UserID != u.ID {
		return "", cuentaFija(accounts.Error{Kind: accounts.KindInvalid}, textos.CuentasEntrarCeremoniaAjena)
	}
	var d confirmData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		return "", err
	}
	if string(d.Bound) != string(hash(token)) {
		return "", cuentaFija(accounts.Error{Kind: accounts.KindInvalid}, textos.CuentasEntrarCeremoniaOtra)
	}
	wu, err := s.loadUser(ctx, u.ID)
	if err != nil {
		return "", err
	}
	cred, err := s.wa.FinishLogin(wu, d.Session, r)
	if err != nil {
		s.ConfirmFailed(ctx, u, ProofPasskey, "passkey no verificada", ip) // idioma: no
		return "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	if err := s.q.UpdateCredential(ctx, store.UpdateCredentialParams{CredentialID: cred.ID, Credential: credJSON}); err != nil {
		return "", err
	}
	return s.Confirm(ctx, u, token, ProofPasskey, ip)
}
