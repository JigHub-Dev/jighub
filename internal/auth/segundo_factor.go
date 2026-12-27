package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Segundo factor al entrar. Entrar con GitHub, Google o el enlace de recuperación a una cuenta con TOTP activo no abre
// sesión: deja un reto (tabla second_factor_challenges) cuyo id viaja en una cookie propia. El reto no autentica a
// nadie ante el resto de jighub; solo sirve para presentar el código en la pantalla «Verificación en dos pasos», y al
// aceptarse se gasta y se abre la sesión. Entrar con una passkey no pasa por aquí: se exige verificación de usuario
// (PIN o biometría) en el registro y en cada entrada, así que la passkey ya es dos factores en uno.

const challengeTTL = 5 * time.Minute

// SecondFactorRequired dice si la cuenta tiene un TOTP confirmado.
func (s *Service) SecondFactorRequired(ctx context.Context, user uuid.UUID) (bool, error) {
	return s.q.HasConfirmedTOTP(ctx, user)
}

// BeginSecondFactor deja un reto para la cuenta. via es lo que ya pasó (github, google o recuperacion).
func (s *Service) BeginSecondFactor(ctx context.Context, u store.User, via, ip string) (uuid.UUID, error) {
	id, err := s.q.CreateSecondFactorChallenge(ctx, store.CreateSecondFactorChallengeParams{UserID: u.ID, Via: via, ExpiresAt: ts(s.now().Add(challengeTTL))})
	if err != nil {
		return uuid.Nil, err
	}
	audit.New(s.q).Log(ctx, audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.SecondFactorRequired, ResourceKind: "user", ResourceID: u.Handle, IP: ip,
		Detail: map[string]any{"via": via}})
	return id, nil
}

// ErrNoChallenge se devuelve cuando el reto no existe, venció o ya se usó.
var ErrNoChallenge = idioma.NuevoError(textos.CuentasEntrarVerificacionUsada)

// Challenge es un reto de segundo factor pendiente.
type Challenge struct {
	ID   uuid.UUID
	User store.User
	Via  string
	// SSO es la conexión por la que la persona entró, si fue por SSO: la sesión que abra el código será una sesión SSO.
	SSO uuid.UUID
}

// SecondFactorChallenge lee un reto sin gastarlo (se puede fallar varias veces dentro del límite de intentos).
func (s *Service) SecondFactorChallenge(ctx context.Context, id uuid.UUID) (Challenge, error) {
	row, err := s.q.GetSecondFactorChallenge(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Challenge{}, ErrNoChallenge
	}
	if err != nil {
		return Challenge{}, err
	}
	u, err := s.q.GetUser(ctx, row.UserID)
	if err != nil {
		return Challenge{}, err
	}
	if u.DisabledAt.Valid {
		return Challenge{}, ErrAccountDisabled
	}
	ch := Challenge{ID: row.ID, User: u, Via: row.Via}
	if row.SsoConnectionID != nil {
		ch.SSO = *row.SsoConnectionID
	}
	return ch, nil
}

// FinishSecondFactor gasta el reto (una sola vez) y abre la sesión. Quien llama ya verificó el código.
func (s *Service) FinishSecondFactor(ctx context.Context, id uuid.UUID, c Client) (store.User, string, error) {
	ch, err := s.SecondFactorChallenge(ctx, id)
	if err != nil {
		return store.User{}, "", err
	}
	if _, err := s.q.TakeSecondFactorChallenge(ctx, id); err != nil {
		return store.User{}, "", ErrNoChallenge
	}
	c.Proof = ProofTOTP
	if ch.Via == "recuperacion" {
		c.Proof = ProofRecovery
	}
	token, err := s.openSession(ctx, ch.User.ID, c, ch.SSO)
	return ch.User, token, err
}

// CancelSecondFactor descarta un reto (la persona se arrepintió).
func (s *Service) CancelSecondFactor(ctx context.Context, id uuid.UUID) {
	_ = s.q.DeleteSecondFactorChallenge(ctx, id)
}
