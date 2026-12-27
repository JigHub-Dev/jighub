package vcuentas

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
	"time"
)

// ProfileVM es la pantalla Ajustes → Perfil.
type ProfileVM struct {
	vbase.Page
	Account   store.User
	PhotoHash string
	Present   vcomunidad.ProfileEditVM // estado, enlaces, README y fijados
}

// PasskeyRow es una passkey registrada.
type PasskeyRow struct {
	ID       string // credential_id en base64url
	Name     string
	Created  time.Time
	LastUsed time.Time
}

// IdentityRow es una cuenta de GitHub o Google vinculada.
type IdentityRow struct {
	ID       uuid.UUID
	Provider string
	Label    string
	Login    string
	Email    string
	Last     time.Time
}

// SecurityVM es la pantalla Ajustes → Seguridad.
type SecurityVM struct {
	vbase.Page
	Passkeys   []PasskeyRow
	Identities []IdentityRow
	Linkable   []vbase.ProviderLink // proveedores configurados que aún no están vinculados
	CanRemove  bool                 // hay más de una forma de entrar
	Activity   []vbase.AuditRow     // lo último que pasó en tu cuenta
	LogHidden  bool                 // esta sesión no puede ver el registro (nació de un SSO)
	LogUnread  bool                 // no se pudo leer: no es que no haya pasado nada
	Owned      auth.Owned           // lo que «Asegurar la cuenta» revocaría
}

// OrgsVM es la lista de organizaciones de una persona.
type OrgsVM struct {
	vbase.Page
	Rows      []OrgRow
	CanCreate bool
	OwnSpace  bool // quien mira tiene espacio personal: sus proyectos no piden organización
	Form      struct{ Slug, Name string }
	Invited   []vbase.NamedInvite                     // invitaciones por contestar (la nube)
	Transfers []store.ListIncomingTransferRequestsRow // peticiones de traspaso por contestar
}

// OrgRow es una organización en una lista.
type OrgRow struct {
	Org      store.Organization
	Role     authz.Role
	Projects int
	Personal bool // es el espacio personal de quien mira
	// Lo de quien mira: si la organización sale en su perfil y quién le propuso ser dueña (pendiente de su respuesta).
	OnProfile    bool
	OwnerOffered bool
	OfferedBy    string
}

// InvitePage es la pantalla pública de una invitación.
type InvitePage struct {
	// AccessUntil es el día en que caducará el acceso que ofrece el enlace; vacío si no caduca.
	AccessUntil string
	Title       string
	Token       string
	Org         store.Organization
	Project     *store.Project // nil en una invitación a la organización
	Inviter     store.User
	Held        authz.Role // lo que quien mira ya tiene y hace que no haya nada que aceptar
	Role        authz.Role
	Note        string
	Providers   []vbase.ProviderLink
	Current     *store.User // quien ya entró, si hay
	Terms       string      // condiciones que acepta quien cree aquí su cuenta (legal.go)
	Origin      string
	Flash       string
	// Closed dice por qué con esta invitación no se puede crear una cuenta; vacío, se puede.
	Closed string
	// NeedsEmail: hay que demostrar el correo antes; Mail: la instalación puede mandar el código. Step es por dónde va.
	NeedsEmail, Mail bool
	Step             string
	Email, Error     string
}

func visExplain(ctx context.Context, v, org string) string {
	switch v {
	case authz.VisPublic:
		return textos.CuentasEntrarVisPublico.T(ctx, org)
	case authz.VisInternal:
		return textos.CuentasEntrarVisInterno.T(ctx)
	}
	return textos.CuentasEntrarVisPrivado.T(ctx, org)
}

// cuentasEntrarDia y cuentasEntrarDiaHora escriben la fecha en hora local y en el idioma de ctx; sin fecha, una raya.
func cuentasEntrarDia(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.Dia(ctx, t.Local())
}

func cuentasEntrarDiaHora(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.DiaHora(ctx, t.Local())
}
