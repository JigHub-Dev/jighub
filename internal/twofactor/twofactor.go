// Package twofactor es la verificación en dos pasos de jighub: un TOTP (RFC 6238, internal/totp) con códigos de
// recuperación de un solo uso.
//
// El secreto vive cifrado en la base con la clave maestra de la instalación (internal/secretbox). Un código de la app
// solo se acepta una vez (se guarda el último paso aceptado). Los códigos de recuperación se guardan como SHA-256 y
// se gastan al usarlos. Cinco intentos fallidos seguidos bloquean la cuenta cinco minutos, y el bloqueo vale también
// para los códigos de recuperación. Cada intento se reserva en la base antes de comparar el código, así que mandarlos a la
// vez no da más de cinco. Todo cambio se audita en la misma transacción que lo hace.
package twofactor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/secret"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/totp"
)

const (
	// MaxAttempts son los fallos seguidos que bloquean la cuenta.
	MaxAttempts = 5
	// LockFor es lo que dura el bloqueo.
	LockFor = 5 * time.Minute
	// RecoveryCodes es cuántos códigos de recuperación se entregan.
	RecoveryCodes = 10

	recoveryLen = 16
	aadPrefix   = "totp:"
)

// Errores con mensaje para la persona.
var (
	ErrInvalidCode    = errors.New("ese código no es correcto: revisa que sea el actual de tu app o uno de recuperación sin usar")
	ErrNotEnabled     = errors.New("la verificación en dos pasos no está activada en esta cuenta")
	ErrAlreadyEnabled = errors.New("la verificación en dos pasos ya está activada: desactívala antes de configurarla de nuevo")
	ErrNoEnrollment   = errors.New("no hay un alta en curso: empieza de nuevo")
)

// LockedError dice que la cuenta está bloqueada por intentos fallidos hasta Until.
type LockedError struct{ Until time.Time }

func (e *LockedError) Error() string {
	mins := int(time.Until(e.Until).Minutes()) + 1
	if mins < 1 {
		mins = 1
	}
	return fmt.Sprintf("demasiados intentos fallidos (%d seguidos bloquean la cuenta %d minutos): espera %d min y vuelve a probar",
		MaxAttempts, int(LockFor/time.Minute), mins)
}

// RetryIn es cuánto falta para que se levante el bloqueo (tope.RetryIn).
func (e *LockedError) RetryIn() time.Duration { return time.Until(e.Until) }

// PolicyError dice que quitar el factor dejaría a la persona fuera de organizaciones que exigen uno.
type PolicyError struct{ Orgs []string }

func (e *PolicyError) Error() string {
	return "no puedes quitar tu único segundo factor: " + strings.Join(e.Orgs, ", ") + " exige verificación en dos pasos o una passkey. Registra una passkey antes"
}

// Service son las operaciones de segundo factor.
type Service struct {
	pool   *pgxpool.Pool
	q      *store.Queries
	master []byte
	now    func() time.Time
	// Issuer es el nombre que muestra la app de autenticación.
	Issuer string
}

// New crea el servicio. master es la clave maestra de la instalación (secretbox.LoadMasterKey).
func New(pool *pgxpool.Pool, master []byte) *Service {
	return &Service{pool: pool, q: store.New(pool), master: master, now: time.Now, Issuer: "jighub"}
}

// SetClock cambia el reloj (pruebas).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Status es el estado del segundo factor de una cuenta.
type Status struct {
	Enabled      bool
	EnabledAt    time.Time
	RecoveryLeft int
	Pending      bool // hay un alta empezada y sin confirmar
}

// Status lee el estado de una cuenta.
func (s *Service) Status(ctx context.Context, user uuid.UUID) (Status, error) {
	row, err := s.q.GetUserTOTP(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	if !row.ConfirmedAt.Valid {
		return Status{Pending: true}, nil
	}
	n, err := s.q.CountRecoveryCodesLeft(ctx, user)
	if err != nil {
		return Status{}, err
	}
	return Status{Enabled: true, EnabledAt: row.ConfirmedAt.Time, RecoveryLeft: int(n)}, nil
}

// Enrollment es lo que se muestra mientras se configura la app.
type Enrollment struct {
	Secret string // base32, para escribirlo a mano
	URI    string // otpauth://, para abrirlo en el teléfono
}

func aad(user uuid.UUID) string { return aadPrefix + user.String() }

func (s *Service) enrollment(user store.User, secretBytes []byte) Enrollment {
	return Enrollment{Secret: totp.EncodeSecret(secretBytes), URI: totp.URI(s.Issuer, user.Handle, secretBytes)}
}

// Begin empieza el alta: genera un secreto nuevo y lo guarda sin confirmar. Si ya había un alta sin terminar, la
// reemplaza.
func (s *Service) Begin(ctx context.Context, user store.User) (Enrollment, error) {
	secretBytes, err := totp.NewSecret()
	if err != nil {
		return Enrollment{}, err
	}
	sealed, err := secretbox.Seal(s.master, aad(user.ID), secretBytes)
	if err != nil {
		return Enrollment{}, err
	}
	n, err := s.q.UpsertPendingTOTP(ctx, store.UpsertPendingTOTPParams{UserID: user.ID, SecretSealed: sealed})
	if err != nil {
		return Enrollment{}, err
	}
	if n == 0 {
		return Enrollment{}, ErrAlreadyEnabled
	}
	return s.enrollment(user, secretBytes), nil
}

// Pending devuelve el alta en curso para volver a mostrarla (recargar la página no cambia el secreto).
func (s *Service) Pending(ctx context.Context, user store.User) (Enrollment, bool, error) {
	row, err := s.q.GetUserTOTP(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.ConfirmedAt.Valid {
		return Enrollment{}, false, nil
	}
	if err != nil {
		return Enrollment{}, false, err
	}
	secretBytes, err := secretbox.Open(s.master, aad(user.ID), row.SecretSealed)
	if err != nil {
		return Enrollment{}, false, fmt.Errorf("no pude abrir el secreto TOTP (¿cambió la clave maestra?): %w", err)
	}
	return s.enrollment(user, secretBytes), true, nil
}

// Cancel descarta un alta sin confirmar.
func (s *Service) Cancel(ctx context.Context, user uuid.UUID) error {
	return s.tx(ctx, func(q *store.Queries) error {
		row, err := q.GetUserTOTP(ctx, user)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && row.ConfirmedAt.Valid {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = q.DeleteUserTOTP(ctx, user)
		return err
	})
}

// Confirm termina el alta con un código de la app. Devuelve los códigos de recuperación en claro: es la única vez que
// existen así.
func (s *Service) Confirm(ctx context.Context, user store.User, code, ip string) ([]string, error) {
	row, err := s.q.GetUserTOTP(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.ConfirmedAt.Valid {
		return nil, ErrNoEnrollment
	}
	if err != nil {
		return nil, err
	}
	secretBytes, err := secretbox.Open(s.master, aad(user.ID), row.SecretSealed)
	if err != nil {
		return nil, err
	}
	at, err := s.reserve(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	step, ok := totp.Verify(secretBytes, code, s.now())
	if !ok {
		return nil, s.fail(ctx, user, ip, "alta", at)
	}
	codes, hashes := newRecoveryCodes()
	err = s.tx(ctx, func(q *store.Queries) error {
		n, err := q.ConfirmTOTP(ctx, store.ConfirmTOTPParams{UserID: user.ID, LastStep: step, At: at.at, OwnLock: at.own})
		if err != nil {
			return err
		}
		if n == 0 {
			if err := s.lockedByOther(ctx, q, user.ID, at); err != nil {
				return err
			}
			return ErrNoEnrollment
		}
		if err := replaceRecoveryCodes(ctx, q, user.ID, hashes); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.TOTPEnabled, ResourceKind: "user", ResourceID: user.Handle, IP: ip})
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// Method dice con qué se pasó el segundo factor.
type Method string

const (
	MethodTOTP     Method = "totp"
	MethodRecovery Method = "recuperacion"
)

// Verify comprueba un código de la app o uno de recuperación de una cuenta con el TOTP activo. Los fallos cuentan
// para el bloqueo; un código de la app no vale dos veces; uno de recuperación se gasta.
func (s *Service) Verify(ctx context.Context, user store.User, code, ip string) (Method, error) {
	row, err := s.q.GetUserTOTP(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.ConfirmedAt.Valid {
		return "", ErrNotEnabled
	}
	if err != nil {
		return "", err
	}
	at, err := s.reserve(ctx, user.ID)
	if err != nil {
		return "", err
	}
	if norm := totp.Normalize(code); norm != "" {
		secretBytes, err := secretbox.Open(s.master, aad(user.ID), row.SecretSealed)
		if err != nil {
			return "", err
		}
		step, ok := totp.Verify(secretBytes, norm, s.now())
		if !ok {
			return "", s.fail(ctx, user, ip, "código", at)
		}
		n, err := s.q.AdvanceTOTPStep(ctx, store.AdvanceTOTPStepParams{UserID: user.ID, LastStep: step, At: at.at, OwnLock: at.own})
		if err != nil {
			return "", err
		}
		if n == 1 {
			return MethodTOTP, nil
		}
		if err := s.lockedByOther(ctx, s.q, user.ID, at); err != nil {
			return "", err
		}
		return "", s.fail(ctx, user, ip, "código ya usado", at) // el mismo código no vale dos veces
	}
	h := recoveryHash(code)
	if h == nil {
		return "", s.fail(ctx, user, ip, "formato", at)
	}
	errWrong := errors.New("código de recuperación que no vale")
	err = s.tx(ctx, func(q *store.Queries) error {
		// Primero el bloqueo (deja la fila tomada hasta el final); si el código no vale, la transacción deshace la limpieza.
		n, err := q.ClearTOTPFailures(ctx, store.ClearTOTPFailuresParams{UserID: user.ID, At: at.at, OwnLock: at.own})
		if err != nil {
			return err
		}
		if n == 0 {
			if err := s.lockedByOther(ctx, q, user.ID, at); err != nil {
				return err
			}
			return ErrNotEnabled
		}
		n, err = q.UseRecoveryCode(ctx, store.UseRecoveryCodeParams{UserID: user.ID, CodeHash: h})
		if err == nil && n == 0 {
			return errWrong
		}
		return err
	})
	if errors.Is(err, errWrong) {
		return "", s.fail(ctx, user, ip, "código de recuperación", at)
	}
	if err != nil {
		return "", err
	}
	left, _ := s.q.CountRecoveryCodesLeft(ctx, user.ID)
	audit.New(s.q).Log(ctx, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.RecoveryCodeUsed, ResourceKind: "user", ResourceID: user.Handle, IP: ip,
		Detail: map[string]any{"quedan": left}})
	return MethodRecovery, nil
}

// attempt es un intento ya reservado en la base.
type attempt struct {
	at  pgtype.Timestamptz // cuándo se reservó
	own pgtype.Timestamptz // el bloqueo que puso esta misma reserva (la quinta); sin valor en las demás
}

// reserve gasta un intento antes de comparar nada. Con la cuenta bloqueada devuelve *LockedError sin mirar el código.
func (s *Service) reserve(ctx context.Context, user uuid.UUID) (attempt, error) {
	now := s.now()
	at := attempt{at: pgtype.Timestamptz{Time: now, Valid: true}}
	res, err := s.q.ReserveTOTPAttempt(ctx, store.ReserveTOTPAttemptParams{
		UserID: user, At: at.at, MaxAttempts: MaxAttempts, LockUntil: pgtype.Timestamptz{Time: now.Add(LockFor), Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if err := s.lockedByOther(ctx, s.q, user, at); err != nil {
			return attempt{}, err
		}
		return attempt{}, &LockedError{Until: now} // el bloqueo se acaba de levantar: que vuelva a probar
	}
	if err != nil {
		return attempt{}, err
	}
	if res.FailedAttempts == 0 { // el contador solo vuelve a cero al llegar al tope
		at.own = res.LockedUntil
	}
	return at, nil
}

// lockedByOther devuelve *LockedError si la cuenta tiene un bloqueo vivo que no puso este intento.
func (s *Service) lockedByOther(ctx context.Context, q *store.Queries, user uuid.UUID, a attempt) error {
	row, err := q.GetUserTOTP(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotEnabled
	}
	if err != nil {
		return err
	}
	if row.LockedUntil.Valid && row.LockedUntil.Time.After(s.now()) && !(a.own.Valid && a.own.Time.Equal(row.LockedUntil.Time)) {
		return &LockedError{Until: row.LockedUntil.Time}
	}
	return nil
}

// fail audita un intento reservado que no valió y devuelve el error que ve la persona. El bloqueo se audita una sola vez,
// por el intento que lo puso (de ahí sale el aviso por correo), aunque quien lo mandó corte la petición.
func (s *Service) fail(ctx context.Context, user store.User, ip, why string, a attempt) error {
	ctx = context.WithoutCancel(ctx)
	rec := audit.New(s.q)
	rec.Log(ctx, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.TOTPFailed, ResourceKind: "user", ResourceID: user.Handle, Result: audit.Denied, IP: ip,
		Detail: map[string]any{"motivo": why}})
	if !a.own.Valid {
		return ErrInvalidCode
	}
	rec.Log(ctx, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.TOTPLocked, ResourceKind: "user", ResourceID: user.Handle, IP: ip,
		Detail: map[string]any{"hasta": a.own.Time.UTC().Format(time.RFC3339)}})
	return &LockedError{Until: a.own.Time}
}

// Disable apaga el segundo factor. Quien llama ya exigió «confirma que eres tú» (internal/auth/confirmar.go). No deja a
// la persona sin ningún factor si es miembro de una organización que lo exige.
func (s *Service) Disable(ctx context.Context, user store.User, ip string) error {
	if err := s.requireEnabled(ctx, user.ID); err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		if n, err := q.CountPasskeys(ctx, user.ID); err != nil {
			return err
		} else if n == 0 {
			orgs, err := q.StrongAuthOrgsOf(ctx, user.ID)
			if err != nil {
				return err
			}
			if len(orgs) > 0 {
				names := make([]string, len(orgs))
				for i, o := range orgs {
					names[i] = o.Name
				}
				return &PolicyError{Orgs: names}
			}
		}
		if _, err := q.DeleteUserTOTP(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteRecoveryCodes(ctx, user.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.TOTPDisabled, ResourceKind: "user", ResourceID: user.Handle, IP: ip})
	})
}

func (s *Service) requireEnabled(ctx context.Context, user uuid.UUID) error {
	has, err := s.q.HasConfirmedTOTP(ctx, user)
	if err == nil && !has {
		return ErrNotEnabled
	}
	return err
}

// RegenerateRecoveryCodes reemplaza los códigos de recuperación (los anteriores dejan de servir). Quien llama ya exigió
// «confirma que eres tú». Devuelve los nuevos en claro, una sola vez.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, user store.User, ip string) ([]string, error) {
	if err := s.requireEnabled(ctx, user.ID); err != nil {
		return nil, err
	}
	codes, hashes := newRecoveryCodes()
	err := s.tx(ctx, func(q *store.Queries) error {
		if err := replaceRecoveryCodes(ctx, q, user.ID, hashes); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.RecoveryCodesRegenerated, ResourceKind: "user", ResourceID: user.Handle, IP: ip})
	})
	return codes, err
}

// Reset quita el segundo factor sin pedir código: es la salida de emergencia de quien administra el servidor
// (`jighub admin dos-pasos-quitar`). Queda en la auditoría.
func (s *Service) Reset(ctx context.Context, user store.User) error {
	return s.tx(ctx, func(q *store.Queries) error {
		if _, err := q.DeleteUserTOTP(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteRecoveryCodes(ctx, user.ID); err != nil {
			return err
		}
		if _, err := q.RevokeAllSessionsOfUser(ctx, user.ID); err != nil { // como toda recuperación de la cuenta
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorKind: "person", Action: audit.TOTPDisabled, ResourceKind: "user", ResourceID: user.Handle,
			Detail: map[string]any{"por": "administración del servidor"}})
	})
}

func (s *Service) tx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func replaceRecoveryCodes(ctx context.Context, q *store.Queries, user uuid.UUID, hashes [][]byte) error {
	if err := q.DeleteRecoveryCodes(ctx, user); err != nil {
		return err
	}
	for _, h := range hashes {
		if err := q.InsertRecoveryCode(ctx, store.InsertRecoveryCodeParams{UserID: user, CodeHash: h}); err != nil {
			return err
		}
	}
	return nil
}

// ---- códigos de recuperación ----

// Alfabeto en minúsculas sin letras ni cifras que se confunden (0/o, 1/l/i): 32 símbolos, 5 bits cada uno.
const recoveryAlphabet = "23456789abcdefghijkmnpqrstuvwxyz"

// newRecoveryCodes genera los códigos en claro (xxxx-xxxx-xxxx-xxxx, 80 bits cada uno) y sus hashes.
func newRecoveryCodes() (codes []string, hashes [][]byte) {
	for i := 0; i < RecoveryCodes; i++ {
		raw := make([]byte, recoveryLen)
		if _, err := rand.Read(raw); err != nil {
			panic("sin aleatoriedad del sistema: " + err.Error())
		}
		var b strings.Builder
		for j, v := range raw {
			if j > 0 && j%4 == 0 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
		}
		code := b.String()
		codes = append(codes, code)
		hashes = append(hashes, secret.Hash(normalizeRecovery(code)))
	}
	return codes, hashes
}

func normalizeRecovery(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}

// recoveryHash devuelve el hash de un código de recuperación escrito por la persona, o nil si no tiene la forma.
func recoveryHash(code string) []byte {
	n := normalizeRecovery(code)
	if len(n) != recoveryLen {
		return nil
	}
	return secret.Hash(n)
}
