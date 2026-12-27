// Package twofactor es la verificación en dos pasos de jighub: un TOTP (RFC 6238, internal/totp) con códigos de
// recuperación de un solo uso.
//
// El secreto vive cifrado en la base con la clave maestra de la instalación (internal/secretbox). Un código de la app
// solo se acepta una vez (se guarda el último paso aceptado). Los códigos de recuperación se guardan como SHA-256 y
// se gastan al usarlos.
//
// Freno del código de la app (6 dígitos, quien pasó el primer factor puede probar): cada MaxAttempts fallos seguidos se
// bloquea, con una espera que crece con los fallos del día (5 min, 15 min, 1 h) y, al llegar a MaxDailyAttempts en un día,
// hasta que el día termine. Un acierto no borra los fallos del día. Cada intento se reserva en la base antes de comparar el
// código, así que mandarlos a la vez no da más. La persona recibe como mucho un aviso de bloqueo al día.
//
// Los códigos de recuperación (80 bits, no se adivinan) no comparten ese bloqueo: son la salida de quien tiene la app
// bloqueada por culpa de otro. Su freno (freno.go) es por cuenta y conexión, para que nadie pueda cerrárselos a la persona
// desde fuera. Todo cambio se audita en la misma transacción que lo hace.
package twofactor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/secret"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/totp"
)

const (
	// MaxAttempts son los fallos seguidos del código de la app que lo bloquean.
	MaxAttempts = 5
	// MaxDailyAttempts son los fallos en un día (Day, desde el primero) tras los que queda bloqueado hasta que el día termine.
	MaxDailyAttempts = 20
	// Day es la ventana en la que se cuentan los fallos del día.
	Day = 24 * time.Hour
	// LockFor es lo que dura un bloqueo con hasta MaxAttempts fallos en el día; LockForSecond, con hasta el doble;
	// LockForLong, con más, y es lo mínimo que dura el del tope diario.
	LockFor       = 5 * time.Minute
	LockForSecond = 15 * time.Minute
	LockForLong   = time.Hour
	// RecoveryCodes es cuántos códigos de recuperación se entregan.
	RecoveryCodes = 10

	recoveryLen = 16
	aadPrefix   = "totp:"
)

// Errores con mensaje para la persona.
var (
	ErrInvalidCode    = idioma.NuevoError(textos.ProyectoBaseBCodigoMalo)
	ErrNotEnabled     = idioma.NuevoError(textos.ProyectoBaseBSinDosPasos)
	ErrAlreadyEnabled = idioma.NuevoError(textos.ProyectoBaseBDosPasosYa)
	ErrNoEnrollment   = idioma.NuevoError(textos.ProyectoBaseBSinAlta)
)

// LockedError dice que hasta Until no se admiten más códigos de la clase de Method.
type LockedError struct {
	Until time.Time
	In    time.Duration // cuánto faltaba al devolverlo
	// Method es MethodTOTP, MethodRecovery o vacío (el alta, cuando todavía no hay otros códigos).
	Method Method
}

func (e *LockedError) Error() string { return e.Mensaje(textos.ProyectoBaseBEnEspanol) }

// Mensaje es el bloqueo en el idioma de ctx.
func (e *LockedError) Mensaje(ctx context.Context) string {
	wait := tope.Wait(e.In)
	switch e.Method {
	case MethodTOTP:
		return textos.ProyectoBaseBBloqueoApp.T(ctx, wait)
	case MethodRecovery:
		return textos.ProyectoBaseBBloqueoRecuperar.T(ctx, wait)
	}
	return textos.ProyectoBaseBBloqueo.T(ctx, wait)
}

// RetryIn es cuánto falta para que se levante el bloqueo (tope.RetryIn).
func (e *LockedError) RetryIn() time.Duration { return e.In }

func (s *Service) locked(until time.Time, m Method) *LockedError {
	return &LockedError{Until: until, In: max(until.Sub(s.now()), time.Second), Method: m}
}

// PolicyError dice que quitar el factor dejaría a la persona fuera de organizaciones que exigen uno.
type PolicyError struct{ Orgs []string }

func (e *PolicyError) Error() string { return e.Mensaje(textos.ProyectoBaseBEnEspanol) }

// Mensaje es la negativa en el idioma de ctx.
func (e *PolicyError) Mensaje(ctx context.Context) string {
	return textos.ProyectoBaseBUnicoFactor.T(ctx, strings.Join(e.Orgs, ", "))
}

// Service son las operaciones de segundo factor.
type Service struct {
	pool   *pgxpool.Pool
	q      *store.Queries
	master []byte
	now    func() time.Time
	// Issuer es el nombre que muestra la app de autenticación.
	Issuer   string
	recovery brake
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
		return Enrollment{}, false, fmt.Errorf("no pude abrir el secreto TOTP (¿cambió la clave maestra?): %w", err) // idioma: no: registro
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
		return nil, s.fail(ctx, user, ip, "alta", at.own.Time, "")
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
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user.ID); err != nil {
			return err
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

// Verify comprueba un código de la app o uno de recuperación de una cuenta con el TOTP activo. Cada clase tiene su freno
// (ver el paquete); un código de la app no vale dos veces; uno de recuperación se gasta.
func (s *Service) Verify(ctx context.Context, user store.User, code, ip string) (Method, error) {
	row, err := s.q.GetUserTOTP(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.ConfirmedAt.Valid {
		return "", ErrNotEnabled
	}
	if err != nil {
		return "", err
	}
	norm := totp.Normalize(code)
	if norm == "" {
		return s.verifyRecovery(ctx, user, code, ip)
	}
	at, err := s.reserve(ctx, user.ID)
	if err != nil {
		return "", err
	}
	secretBytes, err := secretbox.Open(s.master, aad(user.ID), row.SecretSealed)
	if err != nil {
		return "", err
	}
	step, ok := totp.Verify(secretBytes, norm, s.now())
	if !ok {
		return "", s.fail(ctx, user, ip, "código", at.own.Time, MethodTOTP) // idioma: no: detalle de auditoría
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
	return "", s.fail(ctx, user, ip, "código ya usado", at.own.Time, MethodTOTP) // el mismo código no vale dos veces; idioma: no: detalle de auditoría
}

// verifyRecovery gasta un código de recuperación. No mira el bloqueo del código de la app. Lo que no tiene forma de ningún
// código cuenta aquí.
func (s *Service) verifyRecovery(ctx context.Context, user store.User, code, ip string) (Method, error) {
	key := brakeKey{user: user.ID, origin: tope.OriginKey(ip)}
	now := s.now()
	until, last, ok := s.recovery.take(key, now)
	if !ok {
		return "", s.locked(until, MethodRecovery)
	}
	h, why := recoveryHash(code), "formato"
	if h != nil {
		n, err := s.q.UseRecoveryCode(ctx, store.UseRecoveryCodeParams{UserID: user.ID, CodeHash: h})
		if err != nil {
			s.recovery.refund(key)
			return "", err
		}
		if n == 1 {
			s.recovery.refund(key)
			left, _ := s.q.CountRecoveryCodesLeft(ctx, user.ID)
			audit.New(s.q).Log(ctx, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.RecoveryCodeUsed, ResourceKind: "user", ResourceID: user.Handle, IP: ip,
				Detail: map[string]any{"quedan": left}})
			return MethodRecovery, nil
		}
		why = "código de recuperación" // idioma: no: detalle de auditoría
	}
	if !last { // solo el fallo que llena el freno lo anuncia
		until = time.Time{}
	}
	return "", s.fail(ctx, user, ip, why, until, MethodRecovery)
}

// attempt es un intento del código de la app ya reservado en la base.
type attempt struct {
	at  pgtype.Timestamptz // cuándo se reservó
	own pgtype.Timestamptz // el bloqueo que puso esta misma reserva; sin valor si no puso ninguno
}

// reserve gasta un intento antes de comparar nada. Con la cuenta bloqueada devuelve *LockedError sin mirar el código.
func (s *Service) reserve(ctx context.Context, user uuid.UUID) (attempt, error) {
	now := s.now().Truncate(time.Microsecond) // lo que guarda la base: el bloqueo propio se compara por igualdad
	at := attempt{at: pgtype.Timestamptz{Time: now, Valid: true}}
	err := s.tx(ctx, func(q *store.Queries) error {
		row, err := q.LockUserTOTP(ctx, user)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotEnabled
		}
		if err != nil {
			return err
		}
		if row.LockedUntil.Valid && row.LockedUntil.Time.After(now) {
			return s.locked(row.LockedUntil.Time, methodOf(row))
		}
		next, lock := nextAttempt(row, now)
		at.own = lock
		return q.SetTOTPAttempts(ctx, next)
	})
	if err != nil {
		return attempt{}, err
	}
	return at, nil
}

// nextAttempt es la regla: cómo queda la fila al gastar un intento en now y qué bloqueo pone ese intento (sin valor si
// ninguno). En un alta sin confirmar solo cuentan los fallos seguidos: quien está en ella ya ve el secreto.
func nextAttempt(row store.UserTotp, now time.Time) (store.SetTOTPAttemptsParams, pgtype.Timestamptz) {
	next := store.SetTOTPAttemptsParams{UserID: row.UserID, FailedAttempts: row.FailedAttempts + 1, LockedUntil: row.LockedUntil,
		DayFailures: row.DayFailures, DayStartedAt: row.DayStartedAt}
	if row.ConfirmedAt.Valid {
		if !next.DayStartedAt.Valid || now.Sub(next.DayStartedAt.Time) >= Day {
			next.DayFailures, next.DayStartedAt = 0, pgtype.Timestamptz{Time: now, Valid: true}
		}
		next.DayFailures++
	}
	var until time.Time
	switch {
	case next.DayFailures >= MaxDailyAttempts:
		until = next.DayStartedAt.Time.Add(Day)
		if least := now.Add(LockForLong); until.Before(least) {
			until = least
		}
	case next.FailedAttempts < MaxAttempts:
		return next, pgtype.Timestamptz{}
	case next.DayFailures <= MaxAttempts:
		until = now.Add(LockFor)
	case next.DayFailures <= 2*MaxAttempts:
		until = now.Add(LockForSecond)
	default:
		until = now.Add(LockForLong)
	}
	lock := pgtype.Timestamptz{Time: until, Valid: true}
	next.FailedAttempts, next.LockedUntil = 0, lock
	return next, lock
}

func methodOf(row store.UserTotp) Method {
	if row.ConfirmedAt.Valid {
		return MethodTOTP
	}
	return ""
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
		return s.locked(row.LockedUntil.Time, methodOf(row))
	}
	return nil
}

// fail audita un intento ya contado que no valió y devuelve el error que ve la persona. until es el bloqueo que puso este
// intento (cero si ninguno): se audita aunque quien lo mandó corte la petición.
func (s *Service) fail(ctx context.Context, user store.User, ip, why string, until time.Time, m Method) error {
	ctx = context.WithoutCancel(ctx)
	audit.New(s.q).Log(ctx, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: audit.TOTPFailed, ResourceKind: "user", ResourceID: user.Handle, Result: audit.Denied, IP: ip,
		Detail: map[string]any{"motivo": why}})
	if until.IsZero() {
		return ErrInvalidCode
	}
	s.auditLock(ctx, user, ip, until, m)
	return s.locked(until, m)
}

// auditLock anota un bloqueo. De audit.TOTPLocked sale el aviso por correo: solo lo lleva el primero de cada día; los demás
// quedan como audit.TOTPLockedQuiet. El alta no avisa.
func (s *Service) auditLock(ctx context.Context, user store.User, ip string, until time.Time, m Method) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := s.tx(ctx, func(q *store.Queries) error {
		action := audit.TOTPLockedQuiet
		if m != "" {
			now := s.now()
			n, err := q.MarkTOTPAlert(ctx, store.MarkTOTPAlertParams{UserID: user.ID, At: pgtype.Timestamptz{Time: now, Valid: true},
				Since: pgtype.Timestamptz{Time: now.Add(-Day), Valid: true}})
			if err != nil {
				return err
			}
			if n == 1 {
				action = audit.TOTPLocked
			}
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: user.Kind, Action: action, ResourceKind: "user", ResourceID: user.Handle, IP: ip,
			Detail: map[string]any{"hasta": until.UTC().Format(time.RFC3339), "método": string(m)}}) // idioma: no: detalle de auditoría
	})
	if err != nil {
		slog.ErrorContext(ctx, "dos pasos: no se pudo anotar el bloqueo", "error", err)
	}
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
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user.ID); err != nil {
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
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user.ID); err != nil {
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
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user.ID); err != nil {
			return err
		}
		if _, err := q.RevokeAllSessionsOfUser(ctx, user.ID); err != nil { // como toda recuperación de la cuenta
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorKind: "person", Action: audit.TOTPDisabled, ResourceKind: "user", ResourceID: user.Handle,
			Detail: map[string]any{"por": "administración del servidor"}}) // idioma: no: detalle de auditoría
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
