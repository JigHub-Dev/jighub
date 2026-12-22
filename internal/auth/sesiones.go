package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Sesiones activas y aviso de acceso nuevo (docs/CUENTAS-Y-PERMISOS.md, «Sesiones y accesos nuevos»).

// ErrSessionNotFound se devuelve al revocar una sesión que no existe o que es de otra persona. Las dos cosas se confunden a
// propósito: no se revela que el identificador existe.
var ErrSessionNotFound = errors.New("esa sesión no existe o ya se cerró")

// Client es lo que se sabe de quien abre una sesión: su user agent y su IP. Lo da el servidor web desde la petición.
type Client struct {
	UserAgent string
	IP        string
	// Proof es con qué se entró. Lo pone este paquete: una sesión abierta con algo al menos tan fuerte como lo más fuerte de
	// la cuenta nace confirmada (confirmar.go).
	Proof Proof
}

const (
	maxUserAgent = 200
	// touchEvery limita cuántas veces se escribe «visto por última vez» de una sesión.
	touchEvery = time.Minute
	touchMax   = 10000
)

type touchMark struct {
	at time.Time
	ip string
}

// NewSession crea una sesión y devuelve el token para la cookie (en la base solo queda su SHA-256). Guarda la IP y el
// dispositivo, y comprueba si la cuenta ya había entrado desde algo parecido: si no, audita auth.login.new_device y deja el
// aviso que la persona verá en jighub. La primera sesión de una cuenta nunca avisa.
func (s *Service) NewSession(ctx context.Context, user uuid.UUID, c Client) (string, error) {
	return s.openSession(ctx, user, c, uuid.Nil)
}

// NewSSOSession es NewSession para quien entró por la conexión SSO dada: la sesión queda marcada (sso_connection_id y sso_at),
// que es lo que la política «exigir SSO» de la organización comprueba (internal/authz/sso.go), y vale solo para esa
// organización (sso_only_org_id, internal/web/sso_alcance.go).
func (s *Service) NewSSOSession(ctx context.Context, user uuid.UUID, c Client, connection uuid.UUID) (string, error) {
	return s.openSession(ctx, user, c, connection)
}

func newSessionToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (s *Service) openSession(ctx context.Context, user uuid.UUID, c Client, sso uuid.UUID) (string, error) {
	token, err := newSessionToken()
	if err != nil {
		return "", err
	}
	if len(c.UserAgent) > maxUserAgent {
		c.UserAgent = c.UserAgent[:maxUserAgent]
	}
	dev := ParseDevice(c.UserAgent)
	id := uuid.New()
	// De qué organización es la conexión: la sesión que nace de su SSO vale solo para ella. Se lee sin aislamiento por filas
	// porque el segundo paso (/entrar/verificar) no va fijado a ninguna organización; sin poder leerla no hay sesión.
	var only *uuid.UUID
	if sso != uuid.Nil {
		conn, err := s.q.GetSSOConnection(rls.Maintenance(ctx, "sesión SSO: de qué organización es la conexión"), sso)
		if err != nil {
			return "", err
		}
		only = &conn.OrgID
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.LockActiveUser(ctx, user); errors.Is(err, pgx.ErrNoRows) {
			return ErrAccountDisabled
		} else if err != nil {
			return err
		}
		// Un alta de TOTP sin confirmar enseña su secreto a quien abra la página: la que dejó una sesión anterior (quizá de quien
		// manda en el proveedor) no la hereda una entrada por SSO ni una recuperación.
		if sso != uuid.Nil || c.Proof == ProofRecovery {
			if err := q.DeletePendingTOTP(ctx, user); err != nil {
				return err
			}
		}
		if c.Proof == ProofRecovery { // entrar recuperando la cuenta cierra las demás sesiones; entrar normal no cierra nada
			if _, err := q.RevokeAllSessionsOfUser(ctx, user); err != nil {
				return err
			}
		}
		// Quien entra ya no necesita los códigos ni enlaces de recuperación que tenga en el buzón.
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user); err != nil {
			return err
		}
		if err := q.CreateSession(ctx, store.CreateSessionParams{
			ID: id, TokenHash: hash(token), UserID: user, ExpiresAt: ts(s.now().Add(sessionTTL)),
			UserAgent: c.UserAgent, Ip: c.IP, Device: dev.Label(),
		}); err != nil {
			return err
		}
		if err := s.confirmNewSession(ctx, q, user, token, c.Proof); err != nil {
			return err
		}
		if sso != uuid.Nil {
			if err := q.MarkSessionSSO(ctx, store.MarkSessionSSOParams{ID: id, SsoConnectionID: &sso, SsoOnlyOrgID: only}); err != nil {
				return err
			}
		}
		return s.noteDevice(ctx, q, user, id, dev, c.IP)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SetSessionLife cambia cuánto le queda a una sesión viva: corta mientras espera un «Entrar como…», entera al aceptarlo.
func (s *Service) SetSessionLife(ctx context.Context, token string, life time.Duration) error {
	return s.q.SetSessionExpiry(ctx, store.SetSessionExpiryParams{TokenHash: hash(token), ExpiresAt: ts(s.now().Add(life))})
}

func (s *Service) confirmNewSession(ctx context.Context, q *store.Queries, user uuid.UUID, token string, proof Proof) error {
	if proof == ProofNone {
		return nil
	}
	required, err := requiredProof(ctx, q, user)
	if err != nil || !proof.Satisfies(required) {
		return err
	}
	_, err = q.SetSessionConfirmed(ctx, store.SetSessionConfirmedParams{TokenHash: hash(token), UserID: user, ConfirmedAt: ts(s.now()), ConfirmedMethod: string(proof)})
	return err
}

// noteDevice registra el dispositivo de una sesión nueva y avisa si es nuevo en una cuenta que ya tenía alguno.
func (s *Service) noteDevice(ctx context.Context, q *store.Queries, user, session uuid.UUID, dev Device, ip string) error {
	known, err := q.CountKnownDevices(ctx, user)
	if err != nil {
		return err
	}
	inserted, err := q.UpsertKnownDevice(ctx, store.UpsertKnownDeviceParams{UserID: user, Fingerprint: Fingerprint(dev, ip), Label: dev.Label(), FirstIp: ip})
	if err != nil {
		return err
	}
	if !inserted || known == 0 {
		return nil
	}
	if err := q.CreateLoginAlert(ctx, store.CreateLoginAlertParams{UserID: user, SessionID: session, Device: dev.Label(), Ip: ip}); err != nil {
		return err
	}
	return audit.Write(ctx, q, audit.Event{
		ActorID: user, ActorKind: "person", Action: audit.LoginNewDevice, ResourceKind: "session", ResourceID: session.String(), IP: ip,
		Detail: map[string]any{"dispositivo": dev.Label(), "red": NetPrefix(ip)},
	})
}

// Touch anota que la sesión se usó ahora y desde qué IP. Escribe como mucho una vez por minuto por sesión (salvo que la IP
// cambie), para que mirar una página no sea una escritura en la base.
func (s *Service) Touch(ctx context.Context, token, ip string) {
	if token == "" {
		return
	}
	h := hash(token)
	var key [32]byte
	copy(key[:], h)
	now := s.now()
	s.touchMu.Lock()
	if m, ok := s.touched[key]; ok && now.Sub(m.at) < touchEvery && m.ip == ip {
		s.touchMu.Unlock()
		return
	}
	if len(s.touched) >= touchMax {
		s.touched = map[[32]byte]touchMark{}
	}
	s.touched[key] = touchMark{at: now, ip: ip}
	s.touchMu.Unlock()
	if err := s.q.TouchSession(ctx, store.TouchSessionParams{TokenHash: h, LastIp: ip}); err != nil {
		slog.Warn("sesión: no se pudo anotar el último uso", "error", err)
	}
}

// SessionInfo es una sesión activa tal como la ve su dueña.
type SessionInfo struct {
	ID        uuid.UUID
	Device    string
	IP        string // desde donde se abrió
	LastIP    string // desde donde se usó por última vez
	Created   time.Time
	LastSeen  time.Time
	Expires   time.Time
	Current   bool // la sesión de esta petición
	NewDevice bool // abierta desde un dispositivo nuevo, sin que la persona lo haya visto todavía
}

// ListSessions devuelve las sesiones activas de una cuenta. La del token dado va primera y marcada como actual.
func (s *Service) ListSessions(ctx context.Context, user uuid.UUID, currentToken string) ([]SessionInfo, error) {
	rows, err := s.q.ListSessionsOfUser(ctx, store.ListSessionsOfUserParams{UserID: user, TokenHash: hash(currentToken)})
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(rows))
	for _, r := range rows {
		dev := r.Device
		if dev == "" { // sesiones anteriores a esta función
			dev = ParseDevice(r.UserAgent).Label()
		}
		out = append(out, SessionInfo{
			ID: r.ID, Device: dev, IP: r.Ip, LastIP: r.LastIp, Created: r.CreatedAt.Time, LastSeen: r.LastSeenAt.Time, Expires: r.ExpiresAt.Time,
			Current: r.IsCurrent, NewDevice: r.IsNew && !r.IsCurrent,
		})
	}
	return out, nil
}

// RevokeSession cierra una sesión de la cuenta y lo audita. Una sesión de otra cuenta no se toca: da ErrSessionNotFound.
// Devuelve si era la sesión del token dado (quien llama debe entonces borrar su cookie).
func (s *Service) RevokeSession(ctx context.Context, user, session uuid.UUID, currentToken, ip string) (wasCurrent bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.RevokeSessionOfUser(ctx, store.RevokeSessionOfUserParams{ID: session, UserID: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSessionNotFound
		}
		if err != nil {
			return err
		}
		wasCurrent = currentToken != "" && string(row.TokenHash) == string(hash(currentToken))
		return audit.Write(ctx, q, audit.Event{
			ActorID: user, ActorKind: "person", Action: audit.SessionRevoked, ResourceKind: "session", ResourceID: session.String(), IP: ip,
			Detail: map[string]any{"dispositivo": row.Device, "ip_sesion": row.Ip, "propia": wasCurrent},
		})
	})
	return wasCurrent, err
}

// RevokeOtherSessions cierra todas las sesiones de la cuenta menos la del token dado. Devuelve cuántas cerró.
func (s *Service) RevokeOtherSessions(ctx context.Context, user uuid.UUID, currentToken, ip string) (n int64, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if n, err = q.RevokeOtherSessions(ctx, store.RevokeOtherSessionsParams{UserID: user, TokenHash: hash(currentToken)}); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		return audit.Write(ctx, q, audit.Event{
			ActorID: user, ActorKind: "person", Action: audit.OthersRevoked, ResourceKind: "user", ResourceID: user.String(), IP: ip,
			Detail: map[string]any{"sesiones": n},
		})
	})
	return n, err
}

// LoginAlert es el aviso de un acceso desde un dispositivo nuevo.
type LoginAlert struct {
	Device  string
	IP      string
	Created time.Time
}

// PendingAlerts devuelve los avisos de acceso nuevo que la persona todavía no ha visto, sin el de la sesión del token dado
// (quien acaba de entrar desde el dispositivo nuevo no necesita que se lo avisen).
func (s *Service) PendingAlerts(ctx context.Context, user uuid.UUID, currentToken string) ([]LoginAlert, error) {
	rows, err := s.q.ListPendingLoginAlerts(ctx, store.ListPendingLoginAlertsParams{UserID: user, TokenHash: hash(currentToken)})
	if err != nil {
		return nil, err
	}
	out := make([]LoginAlert, 0, len(rows))
	for _, r := range rows {
		out = append(out, LoginAlert{Device: r.Device, IP: r.Ip, Created: r.CreatedAt.Time})
	}
	return out, nil
}

// MarkAlertsSeen da por vistos los avisos de acceso nuevo de la cuenta (se llama al abrir la pantalla de sesiones).
func (s *Service) MarkAlertsSeen(ctx context.Context, user uuid.UUID) error {
	return s.q.MarkLoginAlertsSeen(ctx, user)
}
