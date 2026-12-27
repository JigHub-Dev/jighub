package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Alta con un enlace de invitación. Los de la administración de la instalación dan de alta tal cual, también con el registro
// cerrado. Los de cualquier otra persona (quien es dueña de una organización o de un proyecto, cosa que puede ser cualquiera)
// no crean cuentas con el registro cerrado: solo sirven a quien ya la tiene. Si no está cerrado, son un alta por cuenta
// propia: respetan el tope de cuentas y el límite por IP y por red, y no crean una cuenta sin un correo demostrado. Sin esto,
// invitar, registrar, quitar y repetir crea cuentas sin fin.

var (
	ErrInviteClosed    = idioma.NuevoError(textos.CuentasEntrarInvitacionSinAltas)
	ErrNeedProvenEmail = idioma.NuevoError(textos.CuentasEntrarInvitacionCorreo)
)

// fromAdmin dice si quien invitó administra la instalación y sigue activa. Sin invitador conocido, no.
func (s *Service) fromAdmin(ctx context.Context, q store.Querier, invitedBy *uuid.UUID) (bool, error) {
	return accounts.ByAdmin(ctx, q, invitedBy)

}

// linkAdmin es quien creó el enlace, si al crearlo ya era de la administración: un ascenso posterior no hace que cree cuentas
// lo que se dijo que no las creaba. Que lo siga siendo lo comprueba fromAdmin. Si no, nadie.
func linkAdmin(inv store.OrgInvitation) *uuid.UUID {
	if !inv.CreaCuentas {
		return nil
	}
	return inv.CreatedBy
}

// invitedAccount dice qué reglas tiene dar de alta una cuenta por invitación de invitedBy (un enlace, el SSO o el SCIM): own, las del alta por cuenta propia
// (correo demostrado y límite por IP); si no, ninguna. Falla si así no se puede crear. Una política desconocida cuenta como cerrada.
func (s *Service) invitedAccount(ctx context.Context, q store.Querier, invitedBy *uuid.UUID, policy string) (own bool, err error) {
	if admin, err := s.fromAdmin(ctx, q, invitedBy); err != nil || admin {
		return false, err
	}
	if policy = s.policyNow(ctx, q, policy); policy != SignupInvite && policy != SignupOpen {
		return true, ErrInviteClosed
	}
	return true, s.roomFor(ctx, q, invitedBy)
}

// InvitationNeedsEmail es lo que la pantalla de una invitación pide a quien no tiene cuenta: true, que demuestre su correo.
// ErrInviteClosed o ErrFull: con ella no se puede crear una cuenta.
func (s *Service) InvitationNeedsEmail(ctx context.Context, inv store.OrgInvitation) (bool, error) {
	return s.invitedAccount(ctx, s.q, linkAdmin(inv), s.Signup)
}

// directoryAccountsPerDay es cuántas cuentas nuevas puede crear en 24 h el directorio (SSO o SCIM) de una organización que no
// configuró la administración: con un dominio propio, sin esto una sola organización llena el tope de la instalación.
const directoryAccountsPerDay = 20

// DirectoryAccount decide si el SSO o el SCIM de una organización puede crear una cuenta; by es quien configuró la conexión o el
// token y ip, desde dónde llega. Los de la administración crean sin condiciones; los demás respetan el modo de registro, el tope,
// el límite de altas por IP y red y un cupo diario por organización.
func (s *Service) DirectoryAccount(ctx context.Context, q store.Querier, org uuid.UUID, by *uuid.UUID, ip string) error {
	own, err := s.invitedAccount(ctx, q, by, s.Signup)
	var day *Throttled
	switch {
	case errors.Is(err, ErrDayFull) && errors.As(err, &day):
		return cuentaConDatos(accounts.Error{Kind: accounts.KindRate, Retry: day.Wait}, func(ctx context.Context) string {
			return textos.CuentasEntrarDirLlenoHoy.T(ctx, within(ctx, day.Wait))
		})
	case errors.Is(err, ErrInviteClosed):
		return cuentaFija(accounts.Error{Kind: accounts.KindForbidden}, textos.CuentasEntrarDirCerrado)
	case errors.Is(err, ErrFull):
		return cuentaFija(accounts.Error{Kind: accounts.KindForbidden}, textos.CuentasEntrarDirLleno)
	case err != nil:
		return err
	}
	// Un solo orden en todo el código (accounts.scimLocked): el cerrojo de las altas (lo tomó invitedAccount), la organización,
	// el freno y la fila de la cuenta. También cuando configuró la administración: si la cuenta se creaba antes de pedir la
	// organización, un alta por SSO y otra por SCIM de la misma persona se esperaban la una a la otra.
	if _, err := q.LockOrgForQuota(ctx, org); err != nil || !own {
		return err
	}
	if err = s.AllowNewAccount(ctx, ip); err == nil {
		err = s.throttleIn(ctx, "alta-org:"+org.String(), textos.CuentasEntrarTopeAltasDirectorio, 24*time.Hour, directoryAccountsPerDay)
	}
	var full *Throttled
	if errors.As(err, &full) {
		return cuentaConDatos(accounts.Error{Kind: accounts.KindRate, Retry: full.Wait}, func(ctx context.Context) string {
			return textos.CuentasEntrarDirDemasiadas.T(ctx, full.limit(ctx), within(ctx, full.Wait))
		})
	}
	return err
}

// takeProvenEmail gasta el código ya escrito y devuelve su dirección, que no puede ser a estas alturas la de otra cuenta.
func takeProvenEmail(ctx context.Context, q *store.Queries, code uuid.UUID) (string, error) {
	row, err := q.TakeVerifiedEmailCode(ctx, store.TakeVerifiedEmailCodeParams{ID: code, Purpose: CodeSignup})
	if err != nil {
		return "", errStartAgain
	}
	if err := q.DeleteEmailCodes(ctx, row.Email); err != nil { // los demás códigos de la dirección mueren con este
		return "", err
	}
	if used, err := q.EmailInUse(ctx, row.Email); err != nil || used {
		return "", errors.Join(err, errStartAgain)
	}
	return row.Email, nil
}

// setProvenEmail deja la dirección demostrada en la cuenta recién creada: sirve para avisos y para recuperarla.
func setProvenEmail(ctx context.Context, q *store.Queries, user *store.User, email string) error {
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: user.ID, Email: &email}); err != nil {
		return err
	}
	user.Email = &email
	return q.AddAccountEmail(ctx, store.AddAccountEmailParams{Email: email, UserID: user.ID})
}
