// Package auth reúne la identidad de jighub: passkeys (WebAuthn) y sesiones con cookie.
//
// jighub es su propio emisor de identidad (docs/DECISIONES.md). En esta primera fase solo hay un dueño: el primer
// usuario se registra con una passkey y después se cierra el registro. Entrar es con passkey descubrible (sin escribir
// usuario). Un enlace de recuperación de un solo uso (`jighub admin enlace`) cubre perder la passkey.
package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// CookieName es la cookie de sesión.
	CookieName = "jighub_sesion"
	// CeremonyCookie lleva el id de la ceremonia de WebAuthn en curso.
	CeremonyCookie = "jighub_ceremonia"

	sessionTTL  = 30 * 24 * time.Hour
	ceremonyTTL = 5 * time.Minute
)

// ErrSetupClosed se devuelve al intentar registrarse cuando ya existe el dueño.
var ErrSetupClosed = idioma.NuevoError(textos.CuentasEntrarRegistroCerrado)

var (
	errForeignPasskey = idioma.NuevoError(textos.CuentasEntrarPasskeyAjena)
	errLinkUsed       = idioma.NuevoError(textos.CuentasEntrarEnlaceVencido)
)

// Service ofrece registro, entrada y sesiones.
type Service struct {
	pool   *pgxpool.Pool
	q      store.Querier
	wa     relyingParty // sinPasskeys si la dirección es una IP (sin_dominio.go)
	secure bool
	now    func() time.Time
	// Quota comprueba la cuota de miembros del plan al aceptar una invitación. nil: nada se limita.
	Quota accounts.JoinGate
	// MaxAccounts es el tope de cuentas de personas para las altas por cuenta propia (0: sin tope).
	MaxAccounts int
	// SignupsPerDay es el tope de altas por cuenta propia en 24 h para toda la instalación (0: sin tope).
	SignupsPerDay int
	// Signup es JIGHUB_SIGNUP para las altas con invitación de quien no administra la instalación (vacío: cerrado).
	Signup string
	// SignupDomains, si no está vacío, son los únicos dominios de correo que abren una cuenta por su cuenta (dominios.go).
	SignupDomains []string
	// CodesPerDay es el techo de peticiones de códigos por correo en 24 h para toda la instalación (0: sin techo).
	CodesPerDay int
	// EnterpriseAdminOnly (la nube): solo valen las conexiones SSO que puso la administración. Contact es el contacto público.
	EnterpriseAdminOnly bool
	Contact             string

	touchMu sync.Mutex
	touched map[[32]byte]touchMark

	notes sync.WaitGroup // intentos fallidos que se están anotando (entrada_fallida.go)
}

// New crea el servicio. baseURL fija el Relying Party: el id es el host y el origen es el origen completo.
func New(pool *pgxpool.Pool, q store.Querier, baseURL string, secure bool) (*Service, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("JIGHUB_BASE_URL inválida: %q; se espera la dirección pública, como https://jighub.example.com", config.SinClave(baseURL)) // idioma: no
	}
	var wa relyingParty = sinPasskeys{}
	if !IPAddress(baseURL) {
		if wa, err = webauthn.New(&webauthn.Config{
			RPDisplayName: "jighub",
			RPID:          u.Hostname(),
			RPOrigins:     []string{u.Scheme + "://" + u.Host},
		}); err != nil {
			return nil, fmt.Errorf("JIGHUB_BASE_URL %q no sirve para las passkeys: usa un nombre de dominio válido: %w", baseURL, err) // idioma: no
		}
	}
	return &Service{pool: pool, q: q, wa: wa, secure: secure, now: time.Now, touched: map[[32]byte]touchMark{}}, nil
}

// SetupOpen dice si todavía no hay ningún usuario y por tanto el registro del dueño está abierto.
func (s *Service) SetupOpen(ctx context.Context) (bool, error) {
	n, err := s.q.CountUsers(ctx)
	return n == 0, err
}

// insertOwner inserta el primer usuario como administrador dentro de la transacción. El candado impide que dos altas
// simultáneas (dos registros, o la terminal y un registro) creen dos dueños.
func insertOwner(ctx context.Context, tx pgx.Tx, qtx *store.Queries, id uuid.UUID, handle, displayName string) (store.User, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('jighub-setup'))"); err != nil {
		return store.User{}, err
	}
	if n, err := qtx.CountUsers(ctx); err != nil || n > 0 {
		if err != nil {
			return store.User{}, err
		}
		return store.User{}, ErrSetupClosed
	}
	user, err := qtx.CreateUserWithID(ctx, store.CreateUserWithIDParams{ID: id, Handle: handle, DisplayName: displayName})
	if err != nil {
		return store.User{}, err
	}
	// El dueño de la instalación es su administrador.
	if err := qtx.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: user.ID, IsInstanceAdmin: true}); err != nil {
		return store.User{}, err
	}
	user.IsInstanceAdmin = true
	return user, recordarIdioma(ctx, qtx, &user)
}

// waUser adapta un usuario de la base a webauthn.User.
type waUser struct {
	u     store.User
	creds []webauthn.Credential
}

func (w waUser) WebAuthnID() []byte                         { return w.u.ID[:] }
func (w waUser) WebAuthnName() string                       { return w.u.Handle }
func (w waUser) WebAuthnDisplayName() string                { return w.u.DisplayName }
func (w waUser) WebAuthnCredentials() []webauthn.Credential { return w.creds }

func (s *Service) loadUser(ctx context.Context, id uuid.UUID) (waUser, error) {
	u, err := s.q.GetUser(ctx, id)
	if err != nil {
		return waUser{}, err
	}
	rows, err := s.q.ListCredentials(ctx, id)
	if err != nil {
		return waUser{}, err
	}
	out := waUser{u: u}
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(r.Credential, &c); err != nil {
			return waUser{}, fmt.Errorf("credencial %x ilegible: %w", r.CredentialID[:4], err)
		}
		out.creds = append(out.creds, c)
	}
	return out, nil
}

type registroData struct {
	Handle      string               `json:"handle"`
	DisplayName string               `json:"display_name"`
	UserID      uuid.UUID            `json:"user_id"`
	Session     webauthn.SessionData `json:"session"`
}

// BeginRegistration empieza el registro del dueño con una passkey. No crea nada en la base hasta que termine.
func (s *Service) BeginRegistration(ctx context.Context, handle, displayName string) (uuid.UUID, *protocol.CredentialCreation, error) {
	open, err := s.SetupOpen(ctx)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if !open {
		return uuid.Nil, nil, ErrSetupClosed
	}
	handle = strings.ToLower(strings.TrimSpace(handle))
	displayName = strings.TrimSpace(displayName)
	if err := accounts.CheckNewHandle(ctx, s.q, handle); err != nil {
		return uuid.Nil, nil, err
	}
	if displayName == "" {
		displayName = handle
	}
	if err := accounts.CheckAccountName(ctx, s.q, displayName, handle); err != nil {
		return uuid.Nil, nil, err
	}
	pending := store.User{ID: uuid.New(), Handle: handle, DisplayName: displayName}
	creation, session, err := s.wa.BeginRegistration(waUser{u: pending},
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired,
		}),
	)
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(registroData{Handle: handle, DisplayName: displayName, UserID: pending.ID, Session: *session})
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "registro", Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, creation, err
}

// FinishRegistration valida la respuesta de la passkey, crea al dueño con su credencial y abre sesión.
func (s *Service) FinishRegistration(ctx context.Context, ceremony uuid.UUID, r *http.Request, c Client) (store.User, string, error) {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "registro"})
	if err != nil {
		return store.User{}, "", cuentaFija(accounts.Error{Kind: accounts.KindInvalid}, textos.CuentasEntrarCeremoniaVencida)
	}
	var d registroData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		return store.User{}, "", err
	}
	pending := waUser{u: store.User{ID: d.UserID, Handle: d.Handle, DisplayName: d.DisplayName}}
	cred, err := s.wa.FinishRegistration(pending, d.Session, r)
	if err != nil {
		return store.User{}, "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.User{}, "", err
	}
	defer tx.Rollback(ctx)
	qtx := store.New(tx)
	// El id de la cuenta es el que ya lleva la passkey como identificador de usuario: con otro, la entrada sin usuario no la encontraría.
	user, err := insertOwner(ctx, tx, qtx, d.UserID, d.Handle, d.DisplayName)
	if err != nil {
		return store.User{}, "", err
	}
	if err := qtx.AddCredential(ctx, store.AddCredentialParams{CredentialID: cred.ID, UserID: user.ID, Name: "Primera passkey", Credential: credJSON}); err != nil {
		return store.User{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.User{}, "", err
	}
	c.Proof = ProofPasskey
	token, err := s.NewSession(ctx, user.ID, c)
	return user, token, err
}

// BeginLogin empieza una entrada con passkey descubrible: el usuario no escribe nada. Exige verificación de usuario
// (PIN o biometría): por eso una passkey cuenta como segundo factor y no se pide otro.
func (s *Service) BeginLogin(ctx context.Context) (uuid.UUID, *protocol.CredentialAssertion, error) {
	assertion, session, err := s.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(session)
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "entrada", Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, assertion, err
}

// FinishLogin valida la passkey, actualiza el contador de la credencial y abre sesión.
func (s *Service) FinishLogin(ctx context.Context, ceremony uuid.UUID, r *http.Request, c Client) (u store.User, token string, err error) {
	// known es la cuenta dueña de la passkey presentada, según la base; si luego la entrada falla, sale en su registro.
	var known uuid.UUID
	defer func() {
		if err != nil && known != uuid.Nil {
			s.noteFailedPasskey(known, err, c.IP)
		}
	}()
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "entrada"})
	if err != nil {
		return store.User{}, "", cuentaFija(accounts.Error{Kind: accounts.KindInvalid}, textos.CuentasEntrarCeremoniaVencida)
	}
	var session webauthn.SessionData
	if err := json.Unmarshal(row.Data, &session); err != nil {
		return store.User{}, "", err
	}
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		id, err := uuid.FromBytes(userHandle)
		if err != nil {
			return nil, errForeignPasskey
		}
		w, err := s.loadUser(ctx, id)
		// El identificador de usuario solo no basta: lo escribe quien entra. La credencial tiene que ser de esa cuenta.
		if err == nil && slices.ContainsFunc(w.creds, func(c webauthn.Credential) bool { return bytes.Equal(c.ID, rawID) }) {
			known = id
		}
		return w, err
	}
	user, cred, err := s.wa.FinishPasskeyLogin(handler, session, r)
	if err != nil {
		return store.User{}, "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	if err := s.q.UpdateCredential(ctx, store.UpdateCredentialParams{CredentialID: cred.ID, Credential: credJSON}); err != nil {
		return store.User{}, "", err
	}
	u = user.(waUser).u
	c.Proof = ProofPasskey
	token, err = s.NewSession(ctx, u.ID, c)
	return u, token, err
}

// UserFor devuelve el usuario de un token de sesión, o pgx.ErrNoRows si no vale. Una sesión nacida del SSO de una
// organización solo vale si el contexto dice que la petición es de ella (authz.WithSSOSession): sin decirlo, no hay sesión.
func (s *Service) UserFor(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, pgx.ErrNoRows
	}
	in := store.GetSessionUserParams{TokenHash: hash(token)}
	if ss, ok := authz.SSOSessionFrom(ctx); ok && ss.Open {
		in.SsoOrg = &ss.OrgID
	}
	u, err := s.q.GetSessionUser(ctx, in)
	if err == nil {
		authz.Identify(ctx, u.ID)
	}
	if err == nil && authz.Narrowed(ctx, u.ID) {
		u.IsInstanceAdmin = false
	}
	return u, err
}

// EndSession borra la sesión de ese token.
func (s *Service) EndSession(ctx context.Context, token string) error {
	return s.q.DeleteSession(ctx, hash(token))
}

// RecoveryLink emite un enlace de un solo uso que abre sesión como el dueño. Vence en 15 minutos.
func (s *Service) RecoveryLink(ctx context.Context, baseURL string) (string, error) {
	owner, err := s.q.FirstOwner(ctx)
	if err != nil {
		return "", errors.New("todavía no hay ningún usuario: abre /registro") // idioma: no
	}
	return s.recoveryLinkFor(ctx, baseURL, owner.ID)
}

// RecoveryLinkFor es RecoveryLink para la cuenta de una persona cualquiera: la salida de quien perdió su passkey.
func (s *Service) RecoveryLinkFor(ctx context.Context, baseURL, handle string) (string, error) {
	u, err := s.q.GetUserByHandle(ctx, strings.TrimPrefix(handle, "@"))
	if err != nil || u.Kind != "person" || u.DisabledAt.Valid {
		return "", fmt.Errorf("no hay ninguna persona activa con el usuario %q", handle) // idioma: no
	}
	return s.recoveryLinkFor(ctx, baseURL, u.ID)
}

func (s *Service) recoveryLinkFor(ctx context.Context, baseURL string, uid uuid.UUID) (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(token))
	err := s.q.CreateCeremonyWithID(ctx, store.CreateCeremonyWithIDParams{
		ID: id, Kind: "recuperacion", UserID: &uid, Data: []byte(`{}`), ExpiresAt: ts(s.now().Add(15 * time.Minute)),
	})
	if err != nil {
		return "", err
	}
	// Alguien con acceso al servidor abrió una puerta a la cuenta: su dueña lo ve en su registro de seguridad.
	if u, err := s.q.GetUser(ctx, uid); err == nil {
		audit.New(s.q).Log(ctx, audit.Event{Action: audit.RecoveryLinkCreated, ResourceKind: "user", ResourceID: u.Handle})
	}
	return strings.TrimRight(baseURL, "/") + "/recuperar?t=" + token, nil
}

// UseRecovery consume un enlace de recuperación y abre sesión. Si la cuenta tiene TOTP no abre sesión: devuelve el
// reto de segundo factor (pending) y el token queda vacío.
func (s *Service) UseRecovery(ctx context.Context, token string, c Client) (u store.User, session string, pending uuid.UUID, err error) {
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(token))
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: id, Kind: "recuperacion"})
	if err != nil || row.UserID == nil {
		return store.User{}, "", uuid.Nil, errLinkUsed
	}
	u, err = s.q.GetUser(ctx, *row.UserID)
	if err != nil {
		return store.User{}, "", uuid.Nil, err
	}
	if need, err := s.SecondFactorRequired(ctx, u.ID); err != nil {
		return store.User{}, "", uuid.Nil, err
	} else if need {
		pending, err = s.BeginSecondFactor(ctx, u, "recuperacion", c.IP)
		return u, "", pending, err
	}
	c.Proof = ProofRecovery
	session, err = s.NewSession(ctx, u.ID, c)
	return u, session, uuid.Nil, err
}

// Purge borra sesiones, ceremonias y demás restos vencidos de la entrada. Si una limpieza falla, las otras se hacen igual.
func (s *Service) Purge(ctx context.Context) error {
	_, sessions := s.q.PurgeSessions(ctx)
	_, devices := s.q.PurgeKnownDevices(ctx)
	_, alerts := s.q.PurgeLoginAlerts(ctx)
	_, ceremonies := s.q.PurgeCeremonies(ctx)
	_, challenges := s.q.PurgeSecondFactorChallenges(ctx)
	_, codes := s.q.PurgeEmailCodes(ctx)
	_, throttle := s.q.PurgeThrottle(ctx)
	return errors.Join(sessions, devices, alerts, ceremonies, challenges, codes, throttle)
}

// SetCookie escribe una cookie de la instalación con las banderas seguras.
func (s *Service) SetCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	c := &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode,
	}
	if ttl > 0 {
		c.MaxAge = int(ttl.Seconds())
	} else if ttl < 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// SessionTTL es la duración de una sesión.
func SessionTTL() time.Duration { return sessionTTL }

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
