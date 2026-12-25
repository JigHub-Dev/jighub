package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/db"
	"jighub/internal/fecha"
	"jighub/internal/notify"
	"jighub/internal/social"
	"jighub/internal/store"
)

// Errores con mensaje para la persona.
var (
	ErrSignupClosed      = errors.New("esta instalación no admite cuentas nuevas sin invitación: pídele una a quien administra tu organización; si ya tienes cuenta aquí, entra con la passkey o la cuenta con la que la creaste")
	ErrIdentityTaken     = errors.New("esa cuenta de GitHub o Google ya está vinculada a otra cuenta de jighub")
	ErrAccountDisabled   = errors.New("esa cuenta está desactivada: pide que la reactiven a quien administra esta instalación o tu organización, o entra con otra cuenta")
	ErrLastSignInMethod  = errors.New("no puedes quitar tu única forma de entrar: añade otra primero")
	ErrHandleUnavailable = errors.New("ese nombre ya está en uso o está reservado")
)

// Política de altas (JIGHUB_SIGNUP).
const (
	SignupInvite = "invite"
	SignupOpen   = "open"
	SignupClosed = "closed"
)

// ---- ceremonias OAuth ----

// OAuthData es lo que se recuerda entre salir hacia GitHub o Google y volver.
type OAuthData struct {
	Provider string     `json:"provider"`
	State    string     `json:"state"`
	Nonce    string     `json:"nonce"`
	Verifier string     `json:"verifier"`
	LinkUser *uuid.UUID `json:"link_user,omitempty"` // vincular a esta cuenta en vez de entrar
	// Invitation es el secreto del enlace con el que se quedará la cuenta si hay que crearla. No se guarda: la ceremonia lleva
	// sus resúmenes (InvitationHashes).
	Invitation       string   `json:"-"`
	InvitationHashes [][]byte `json:"invitation_hashes,omitempty"`
	// SSOConsent dice que la ceremonia SSO salió de la pantalla «Vincular» (un POST con la protección CSRF del sitio). Vive en la
	// ceremonia, en el servidor: sin ella la vuelta no vincula una identidad ni suma la cuenta a la organización.
	SSOConsent bool `json:"sso_consent,omitempty"`
	// IdPInitiated marca una respuesta SAML que no contesta a ninguna petición. No hay ceremonia que guardar.
	IdPInitiated bool `json:"-"`
	// SSOTest marca la entrada de prueba de una conexión SSO (sso.go): comprueba el id_token y no abre sesión ni crea nada.
	SSOTest bool `json:"sso_test,omitempty"`
	// Confirm marca una vuelta por el proveedor para «confirma que eres tú» (confirmar.go): no abre sesión ni liga nada.
	Confirm *ProviderConfirm `json:"confirm,omitempty"`
	// Clicked: la entrada SSO la empezó un botón de jighub (un POST, con la protección CSRF del sitio). Sin él (un enlace, una
	// dirección escrita o el panel del proveedor), quien no tenía sesión la confirma antes de que se abra.
	Clicked bool `json:"clicked,omitempty"`
}

// BeginOAuth guarda la ceremonia y devuelve su id (va en una cookie).
func (s *Service) BeginOAuth(ctx context.Context, d OAuthData) (uuid.UUID, error) {
	d.InvitationHashes = d.invitationHashes()
	b, _ := json.Marshal(d)
	return s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "oauth", UserID: d.LinkUser, Data: b, ExpiresAt: ts(s.now().Add(10 * time.Minute))})
}

// Invited dice si la ceremonia salió de un enlace de invitación.
func (d OAuthData) Invited() bool { return len(d.invitationHashes()) > 0 }

func (d OAuthData) invitationHashes() [][]byte {
	if d.Invitation != "" {
		return accounts.LinkHashes(d.Invitation)
	}
	return d.InvitationHashes
}

// TakeOAuth consume la ceremonia (una sola vez).
func (s *Service) TakeOAuth(ctx context.Context, id uuid.UUID) (OAuthData, error) {
	var d OAuthData
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: id, Kind: "oauth"})
	if err != nil {
		return d, errors.New("la autorización venció o ya se usó: empieza de nuevo")
	}
	return d, json.Unmarshal(row.Data, &d)
}

// SocialOutcome dice qué pasó con una entrada social.
type SocialOutcome struct {
	User    store.User
	Token   string // token de sesión (vacío al vincular)
	Created bool
	Linked  bool
	// Pending es el reto de segundo factor cuando la cuenta tiene TOTP: no hay sesión (Token vacío) hasta que se
	// presente el código (ver segundo_factor.go).
	Pending uuid.UUID
}

// SocialOptions son las reglas con las que se resuelve una entrada social.
type SocialOptions struct {
	Policy    string // SignupInvite, SignupOpen o SignupClosed
	UserAgent string
	IP        string
	// OnCreate corre dentro de la transacción que crea una cuenta (por ejemplo para sumarla a la organización de la
	// instalación). first es verdadero si es el primer usuario: el dueño de la instalación.
	OnCreate func(ctx context.Context, q *store.Queries, u store.User, first bool) error
	// NoFirst impide que esta entrada cree la primera cuenta de la instalación (la web: solo /registro o la terminal).
	NoFirst bool
	// AllowNew frena las altas sin invitación desde una misma IP. nil: sin freno.
	AllowNew func(ctx context.Context, ip string) error
}

// LoginWithProfile resuelve el perfil de un proveedor: entra con una identidad ya vinculada, vincula a la cuenta que lo
// pidió, o crea una cuenta nueva (la primera de la instalación, con invitación, o si la política es abierta). Nunca vincula
// por coincidencia de correo: solo la persona ya identificada puede vincular.
func (s *Service) LoginWithProfile(ctx context.Context, p social.Profile, d OAuthData, o SocialOptions) (SocialOutcome, error) {
	out, err := s.loginWithProfile(ctx, p, d, o)
	// Con d.LinkUser ya hay sesión: es vincular, no un intento de entrada.
	if err != nil && d.LinkUser == nil && p.Subject != "" {
		s.noteFailedIdentity(p.Provider, p.Subject, providerLabel(p.Provider), err, o.IP)
	}
	return out, err
}

func (s *Service) loginWithProfile(ctx context.Context, p social.Profile, d OAuthData, o SocialOptions) (SocialOutcome, error) {
	if p.Subject == "" {
		return SocialOutcome{}, errors.New("el proveedor no devolvió una identidad")
	}
	if d.LinkUser != nil {
		return s.link(ctx, p, *d.LinkUser, o)
	}
	o.Policy = s.policyNow(ctx, s.q, o.Policy)
	id, err := s.q.GetIdentity(ctx, store.GetIdentityParams{Provider: p.Provider, Subject: p.Subject})
	switch {
	case err == nil:
		u, err := s.q.GetUser(ctx, id.UserID)
		if err != nil {
			return SocialOutcome{}, err
		}
		if u.DisabledAt.Valid {
			return SocialOutcome{}, ErrAccountDisabled
		}
		email := optStr(p.Email)
		if err := s.q.TouchIdentity(ctx, store.TouchIdentityParams{ID: id.ID, Login: p.Login, Email: email, EmailVerified: p.EmailVerified, AvatarUrl: p.AvatarURL}); err != nil {
			return SocialOutcome{}, err
		}
		if need, err := s.SecondFactorRequired(ctx, u.ID); err != nil {
			return SocialOutcome{}, err
		} else if need {
			pending, err := s.BeginSecondFactor(ctx, u, p.Provider, o.IP)
			return SocialOutcome{User: u, Pending: pending}, err
		}
		tok, err := s.NewSession(ctx, u.ID, Client{UserAgent: o.UserAgent, IP: o.IP, Proof: ProofProvider})
		if err == nil {
			audit.New(s.q).Log(ctx, audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: "auth.login." + p.Provider, ResourceKind: "user", ResourceID: u.Handle, IP: o.IP})
		}
		return SocialOutcome{User: u, Token: tok}, err
	case !errors.Is(err, pgx.ErrNoRows):
		return SocialOutcome{}, err
	}
	return s.signUp(ctx, p, d, o)
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Service) link(ctx context.Context, p social.Profile, user uuid.UUID, o SocialOptions) (SocialOutcome, error) {
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return SocialOutcome{}, err
	}
	if existing, err := s.q.GetIdentity(ctx, store.GetIdentityParams{Provider: p.Provider, Subject: p.Subject}); err == nil {
		if existing.UserID == user {
			return SocialOutcome{User: u, Linked: true}, nil
		}
		return SocialOutcome{}, ErrIdentityTaken
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if _, err := q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: user, Provider: p.Provider, Subject: p.Subject, Login: p.Login,
			Email: optStr(p.Email), EmailVerified: p.EmailVerified, DisplayName: p.Name, AvatarUrl: p.AvatarURL}); err != nil {
			return err
		}
		if u.Email == nil && p.EmailVerified && p.Email != "" {
			// Desde aquí los avisos de seguridad van a esta dirección: se avisa a la que los recibía hasta ahora.
			prev := ""
			if pr, err := q.GetPrefs(ctx, user); err == nil {
				prev = pr.Email
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: user, Email: optStr(p.Email)}); err != nil {
				return err
			}
			if err := notify.RecordEmailChange(ctx, q, audit.Event{ActorID: user, ActorKind: u.Kind, Action: audit.AccountEmailChanged, IP: o.IP,
				Detail: map[string]any{"origen": "proveedor", "nueva": notify.MaskEmail(p.Email)}}, user, u.Handle, prev, p.Email); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user, ActorKind: u.Kind, Action: audit.IdentityLinked, ResourceKind: "identity", ResourceID: p.Provider, IP: o.IP,
			Detail: map[string]any{"login": p.Login}})
	})
	if isUniqueViolation(err) {
		return SocialOutcome{}, ErrIdentityTaken
	}
	return SocialOutcome{User: u, Linked: true}, err
}

func (s *Service) signUp(ctx context.Context, p social.Profile, d OAuthData, o SocialOptions) (SocialOutcome, error) {
	var out SocialOutcome
	// own: el alta sigue las reglas de quien se registra por su cuenta (invitados.go).
	proven := p.EmailVerified && p.Email != ""
	invited, hashes := d.Invited(), d.invitationHashes()
	own := !invited && o.Policy == SignupOpen
	if invited {
		link, err := accounts.FindLink(ctx, s.q, hashes, uuid.Nil)
		switch {
		case accounts.KindOf(err) == accounts.KindNotFound: // lo dice la transacción
		case err != nil:
			return out, err
		default:
			if own, err = s.invitedAccount(ctx, s.q, linkAdmin(link.Inv), o.Policy); err != nil {
				return out, err
			}
			if own && !proven {
				return out, ErrNeedProvenEmail
			}
		}
	}
	if own && o.AllowNew != nil {
		if err := o.AllowNew(ctx, o.IP); err != nil {
			return out, err
		}
	}
	err := s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		first := n == 0
		// self: el alta va con las reglas de quien se registra por su cuenta.
		self := false
		var link accounts.Link
		switch {
		case first && o.NoFirst:
			return ErrNeedOwner
		case first:
		case invited:
			if link, err = accounts.FindLink(ctx, q, hashes, uuid.Nil); err != nil {
				return deadLink(err)
			}
			if own, err := s.invitedAccount(ctx, q, linkAdmin(link.Inv), o.Policy); err != nil {
				return err
			} else if own && !proven {
				return ErrNeedProvenEmail
			} else {
				self = own
			}
		case o.Policy == SignupOpen:
			self = true
		default:
			return ErrSignupClosed
		}
		if self {
			if err := s.admitted(ctx, q, p.Email, proven); err != nil {
				return err
			}
		}
		if !first {
			if err := s.roomFor(ctx, q, linkAdmin(link.Inv)); err != nil {
				return err
			}
		}
		if link.Inv.ID != uuid.Nil { // la organización antes que la fila de la cuenta, como en SCIM (DirectoryAccount)
			if _, err := q.LockOrgForQuota(ctx, link.Inv.OrgID); err != nil {
				return err
			}
		}
		handle, err := s.uniqueHandle(ctx, q, p.Login)
		if err != nil {
			return err
		}
		name := p.Name
		if name == "" {
			name = handle
		}
		if name, err = accounts.ProviderName(ctx, q, name, handle); err != nil {
			return err
		}
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: name})
		if err != nil {
			return err
		}
		if first {
			if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
				return err
			}
			u.IsInstanceAdmin = true
		}
		if p.EmailVerified {
			// u es lo que reciben OnCreate, la invitación y quien llamó: lleva la dirección que queda guardada.
			u.Email = optStr(p.Email)
			if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: u.Email}); err != nil {
				return err
			}
		}
		if _, err := q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: u.ID, Provider: p.Provider, Subject: p.Subject, Login: p.Login,
			Email: optStr(p.Email), EmailVerified: p.EmailVerified, DisplayName: p.Name, AvatarUrl: p.AvatarURL}); err != nil {
			return err
		}
		if link.Inv.ID != uuid.Nil {
			if err := accounts.ClaimInvitation(ctx, q, s.Quota, link, u, o.IP); err != nil {
				return err
			}
		}
		if o.OnCreate != nil {
			if err := o.OnCreate(ctx, q, u, first); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, q, audit.Event{ActorID: u.ID, ActorKind: "person", Action: audit.SignUp, ResourceKind: "user", ResourceID: u.Handle, IP: o.IP,
			Detail: map[string]any{"proveedor": p.Provider, "primero": first, "invitación": link.Inv.ID != uuid.Nil}}); err != nil {
			return err
		}
		out = SocialOutcome{User: u, Created: true}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return SocialOutcome{}, ErrIdentityTaken
		}
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{ActorKind: "person", ResourceKind: "invitation", IP: o.IP})
		return SocialOutcome{}, err
	}
	out.Token, err = s.NewSession(ctx, out.User.ID, Client{UserAgent: o.UserAgent, IP: o.IP, Proof: ProofProvider})
	return out, err
}

// inTx corre fn en una transacción con un candado, para que dos altas simultáneas no creen dos primeros usuarios.
func (s *Service) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	return s.inTxIn(ctx, func(_ context.Context, q *store.Queries) error { return fn(q) })
}

// inTxIn es inTx para cuando fn llama a quien consulta la base por su cuenta (el freno de altas): eso va con el contexto que
// recibe fn y no pide otra conexión (db.WithTx).
func (s *Service) inTxIn(ctx context.Context, fn func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('jighub-signup'))"); err != nil {
		return err
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isUniqueViolation(err error) bool { return store.IsUnique(err) }

// uniqueHandle deriva un nombre de usuario válido y libre de un nombre de GitHub o del correo.
func (s *Service) uniqueHandle(ctx context.Context, q *store.Queries, base string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.':
			if b.Len() > 0 {
				b.WriteByte('-')
			}
		}
	}
	h := strings.Trim(b.String(), "-")
	if len(h) > 32 {
		h = strings.Trim(h[:32], "-")
	}
	if len(h) < 2 || accounts.Impersonates(h) { // «admin-2» seguiría siéndolo
		h = "usuario"
	}
	for i := 1; i < 100; i++ {
		cand := h
		if i > 1 {
			cand = h + "-" + strconv.Itoa(i)
		}
		if accounts.ValidHandle(cand) != nil {
			continue
		}
		if err := accounts.CheckNewHandle(ctx, q, cand); err == nil {
			return cand, nil
		} else if accounts.KindOf(err) == 0 {
			return "", err
		}
	}
	return "", ErrHandleUnavailable
}

// ---- registro con invitación (passkey) ----

type invitadoData struct {
	registroData
	Link []byte    `json:"link"` // el resumen del enlace de invitación
	Code uuid.UUID `json:"code"` // el código del correo demostrado; cero en las invitaciones de la administración
}

// deadLink es el fallo de un alta cuyo enlace dejó de valer; los demás errores pasan como están.
func deadLink(err error) error {
	if accounts.KindOf(err) == accounts.KindNotFound {
		return &accounts.Error{Kind: accounts.KindInvalid, Msg: "esa invitación no existe, ya se usó o venció"}
	}
	return err
}

// BeginInvitedRegistration empieza el alta con passkey de alguien que abrió un enlace de invitación. proof es el código de correo ya
// escrito en este navegador (uuid.Nil: ninguno); solo lo exigen las invitaciones que no son de la administración.
func (s *Service) BeginInvitedRegistration(ctx context.Context, token, handle, displayName string, proof uuid.UUID, ip string) (uuid.UUID, *protocol.CredentialCreation, error) {
	link, err := accounts.FindLink(ctx, s.q, accounts.LinkHashes(token), uuid.Nil)
	if err != nil {
		return uuid.Nil, nil, deadLink(err)
	}
	own, err := s.InvitationNeedsEmail(ctx, link.Inv)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if !own {
		proof = uuid.Nil
	} else if _, verified, err := s.PendingEmail(ctx, proof, CodeSignup); err != nil || !verified {
		return uuid.Nil, nil, ErrNeedProvenEmail
	} else if err := s.newAccountFits(ctx, ip); err != nil { // antes de crear la passkey en su aparato
		return uuid.Nil, nil, err
	}
	handle = strings.ToLower(strings.TrimSpace(handle))
	if err := accounts.CheckNewHandle(ctx, s.q, handle); err != nil {
		return uuid.Nil, nil, err
	}
	if displayName = strings.TrimSpace(displayName); displayName == "" {
		displayName = handle
	}
	if err := accounts.CheckAccountName(ctx, s.q, displayName, handle); err != nil {
		return uuid.Nil, nil, err
	}
	pending := store.User{ID: uuid.New(), Handle: handle, DisplayName: displayName}
	creation, session, err := s.wa.BeginRegistration(waUser{u: pending},
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}))
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(invitadoData{registroData{Handle: handle, DisplayName: displayName, UserID: pending.ID, Session: *session}, link.Inv.TokenHash, proof})
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "registro-invitado", Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, creation, err
}

// FinishInvitedRegistration valida la passkey, crea la cuenta, le deja tomado el enlace y abre sesión. Lo que el enlace da se
// acepta después, a mano.
func (s *Service) FinishInvitedRegistration(ctx context.Context, ceremony uuid.UUID, r *http.Request, c Client, onCreate func(context.Context, *store.Queries, store.User, bool) error) (store.User, string, error) {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "registro-invitado"})
	if err != nil {
		return store.User{}, "", &accounts.Error{Kind: accounts.KindInvalid, Msg: "la ceremonia venció o no existe: empieza de nuevo"}
	}
	var d invitadoData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		return store.User{}, "", err
	}
	cred, err := s.wa.FinishRegistration(waUser{u: store.User{ID: d.UserID, Handle: d.Handle, DisplayName: d.DisplayName}}, d.Session, r)
	if err != nil {
		return store.User{}, "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	var user store.User
	if link, err := accounts.FindLink(ctx, s.q, [][]byte{d.Link}, uuid.Nil); err == nil {
		if own, err := s.InvitationNeedsEmail(ctx, link.Inv); err != nil {
			return store.User{}, "", err
		} else if own {
			if err := s.AllowNewAccount(ctx, c.IP); err != nil {
				return store.User{}, "", err
			}
		}
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		link, err := accounts.FindLink(ctx, q, [][]byte{d.Link}, uuid.Nil)
		if err != nil {
			return deadLink(err)
		}
		own, err := s.invitedAccount(ctx, q, linkAdmin(link.Inv), s.Signup)
		if err != nil {
			return err
		}
		email := ""
		if own {
			if email, err = takeProvenEmail(ctx, q, d.Code); err != nil {
				return err
			}
			if err := s.admitted(ctx, q, email, true); err != nil {
				return err
			}
		}
		// La organización antes que la fila de la cuenta, como en SCIM (DirectoryAccount).
		if _, err := q.LockOrgForQuota(ctx, link.Inv.OrgID); err != nil {
			return err
		}
		if user, err = q.CreateUserWithID(ctx, store.CreateUserWithIDParams{ID: d.UserID, Handle: d.Handle, DisplayName: d.DisplayName}); err != nil {
			return err
		}
		if err := q.AddCredential(ctx, store.AddCredentialParams{CredentialID: cred.ID, UserID: user.ID, Name: "Primera passkey", Credential: credJSON}); err != nil {
			return err
		}
		if own {
			if err := setProvenEmail(ctx, q, &user, email); err != nil {
				return err
			}
		}
		if err := accounts.ClaimInvitation(ctx, q, s.Quota, link, user, c.IP); err != nil {
			return err
		}
		if onCreate != nil {
			if err := onCreate(ctx, q, user, false); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: "person", Action: audit.SignUp, ResourceKind: "user", ResourceID: user.Handle, IP: c.IP,
			Detail: map[string]any{"proveedor": "passkey", "invitación": true}})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return store.User{}, "", ErrHandleUnavailable
		}
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{ActorKind: "person", ResourceKind: "invitation", IP: c.IP})
		return store.User{}, "", err
	}
	c.Proof = ProofPasskey
	tok, err := s.NewSession(ctx, user.ID, c)
	return user, tok, err
}

// ---- passkeys de una cuenta que ya entró ----

// BeginAddPasskey empieza a registrar otra passkey para una cuenta (excluye las que ya tiene).
func (s *Service) BeginAddPasskey(ctx context.Context, user uuid.UUID) (uuid.UUID, *protocol.CredentialCreation, error) {
	u, err := s.loadUser(ctx, user)
	if err != nil {
		return uuid.Nil, nil, err
	}
	creation, session, err := s.wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}),
		webauthn.WithExclusions(webauthn.Credentials(u.creds).CredentialDescriptors()))
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(session)
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "agregar-passkey", UserID: &user, Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, creation, err
}

// FinishAddPasskey valida y guarda la nueva passkey. Devuelve el usuario al que pertenecía la ceremonia.
func (s *Service) FinishAddPasskey(ctx context.Context, ceremony, expectUser uuid.UUID, name, ip string, r *http.Request) error {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "agregar-passkey"})
	if err != nil || row.UserID == nil || *row.UserID != expectUser {
		return &accounts.Error{Kind: accounts.KindInvalid, Msg: "la ceremonia venció o no es tuya: empieza de nuevo"}
	}
	var session webauthn.SessionData
	if err := json.Unmarshal(row.Data, &session); err != nil {
		return err
	}
	u, err := s.loadUser(ctx, expectUser)
	if err != nil {
		return err
	}
	cred, err := s.wa.FinishRegistration(u, session, r)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	if name = strings.TrimSpace(name); name == "" || len(name) > 60 {
		name = "Passkey del " + fecha.Dia(s.now())
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		if err := q.AddCredential(ctx, store.AddCredentialParams{CredentialID: cred.ID, UserID: expectUser, Name: name, Credential: credJSON}); err != nil {
			return err
		}
		if err := q.DeleteRecoveryEmailCodesOfUser(ctx, expectUser); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorID: expectUser, ActorKind: u.u.Kind, Action: audit.PasskeyAdded, ResourceKind: "passkey", ResourceID: name, IP: ip})
	})
}

// RemovePasskey quita una passkey; no deja a la cuenta sin ninguna forma de entrar.
func (s *Service) RemovePasskey(ctx context.Context, user uuid.UUID, credentialID []byte, ip string) error {
	return s.inTx(ctx, func(q *store.Queries) error { return removePasskey(ctx, q, user, credentialID, ip) })
}

// removePasskey es RemovePasskey dentro de una transacción que tiene el cerrojo de inTx.
func removePasskey(ctx context.Context, q *store.Queries, user uuid.UUID, credentialID []byte, ip string) error {
	if n, err := q.CountSignInMethods(ctx, user); err != nil {
		return err
	} else if n <= 1 {
		return ErrLastSignInMethod
	}
	if err := guardLastFactor(ctx, q, user); err != nil {
		return err
	}
	n, err := q.DeleteCredentialOf(ctx, store.DeleteCredentialOfParams{CredentialID: credentialID, UserID: user})
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("esa passkey no existe")
	}
	if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user); err != nil {
		return err
	}
	return audit.Write(ctx, q, audit.Event{ActorID: user, Action: audit.PasskeyRemoved, ResourceKind: "passkey", IP: ip})
}

// RemoveIdentity desvincula GitHub o Google; no deja a la cuenta sin ninguna forma de entrar.
func (s *Service) RemoveIdentity(ctx context.Context, user, identity uuid.UUID, ip string) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		if n, err := q.CountSignInMethods(ctx, user); err != nil {
			return err
		} else if n <= 1 {
			return ErrLastSignInMethod
		}
		ids, err := q.ListIdentities(ctx, user)
		if err != nil {
			return err
		}
		provider := ""
		for _, i := range ids {
			if i.ID == identity {
				provider = i.Provider
			}
		}
		n, err := q.DeleteIdentity(ctx, store.DeleteIdentityParams{ID: identity, UserID: user})
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("esa forma de entrar no existe")
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user, Action: audit.IdentityUnlinked, ResourceKind: "identity", ResourceID: identity.String(), IP: ip,
			Detail: map[string]any{"proveedor": provider}})
	})
}

// ErrLastStrongFactor se devuelve al quitar la última passkey de quien no tiene TOTP y es miembro o colaborador externo
// de una organización que exige verificación en dos pasos: se quedaría sin poder abrir sus proyectos.
var ErrLastStrongFactor = errors.New("no puedes quitar tu última passkey: una organización tuya exige verificación en dos pasos o una passkey. Activa antes la verificación en dos pasos")

// guardLastFactor impide quitar la única passkey cuando la cuenta se quedaría sin passkey ni TOTP dentro de una
// organización con la política «exigir 2FA o passkey».
func guardLastFactor(ctx context.Context, q *store.Queries, user uuid.UUID) error {
	if n, err := q.CountPasskeys(ctx, user); err != nil || n > 1 {
		return err
	}
	if has, err := q.HasConfirmedTOTP(ctx, user); err != nil || has {
		return err
	}
	orgs, err := q.StrongAuthOrgsOf(ctx, user)
	if err != nil {
		return err
	}
	if len(orgs) > 0 {
		return ErrLastStrongFactor
	}
	return nil
}
