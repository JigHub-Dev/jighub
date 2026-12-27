package vcuentas

import (
	"context"

	"github.com/google/uuid"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// appInitial es la letra de una aplicación sin logo.
func appInitial(name string) string {
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return "?"
}

// ConsentVM es la pantalla «Autorizar una aplicación».
type ConsentVM struct {
	vbase.Page
	App          store.OauthApp
	Owner        string
	Scopes       []oauthsrv.ScopeInfo
	Extras       []oauthsrv.ScopeInfo // casillas sin marcar de un cliente MCP
	Marked       map[string]bool
	First        bool // sin rol en ningún proyecto: «Todo» no viene marcado
	Orgs         []oauthsrv.OrgChoice
	Blocked      []string                    // organizaciones donde no tendrá acceso hasta que un dueño la apruebe
	SSOOrgs      []store.ListSSOGatedOrgsRow // organizaciones donde habrá que autorizarla con SSO
	Requested    map[uuid.UUID]bool          // de esas, a las que ya pidió la aprobación
	Projects     []vbase.ProjectOpt
	Some         bool // «solo lo que elija» venía marcado
	ReturnTo     string
	Handle       string
	Hidden       map[string]string
	ResourceName string
	Third        bool // no es de quien administra la instalación: la pantalla lo marca
	Limit        int  // si la tiene instalada solo para algunos proyectos, cuántos
}

// OAuthGrantsVM es «Aplicaciones instaladas»: lo instalado y lo autorizado por la persona.
type OAuthGrantsVM struct {
	vbase.Page
	Installed []InstalledRow
	Rows      []OAuthGrantRow
}

// InstalledRow es una aplicación instalada, o que usan los miembros de una organización.
type InstalledRow struct {
	oauthsrv.Installed
	Scopes   []oauthsrv.ScopeInfo
	Reach    string
	LastUsed time.Time
}

// OAuthGrantRow es una autorización.
type OAuthGrantRow struct {
	ID       uuid.UUID
	Name     string
	ClientID string
	Owner    string
	HasLogo  bool
	Scopes   []oauthsrv.ScopeInfo
	Reach    string
	Created  time.Time
	LastUsed time.Time
	Dynamic  bool
	Third    bool // de terceros: ni de quien administra la instalación ni registrada sola
	Expired  bool // dejó de usarse: ya no puede actuar
}

// OAuthScopeOpt es un permiso que la aplicación puede pedir.
type OAuthScopeOpt struct {
	Scope   string
	Label   string
	Risk    bool
	Checked bool
}

// OAuthAppForm es lo que se escribe en el formulario de una aplicación.
type OAuthAppForm struct {
	Name, Description, Homepage, Redirects string
	Confidential                           bool
	Scopes                                 map[string]bool
}

// quienPierdeAcceso es la parte de la pregunta de borrar que dice a cuántas personas afecta; users < 0, que no se sabe.
func quienPierdeAcceso(ctx context.Context, users int32) string {
	if users < 0 {
		return textos.ErrPPerderanSin.T(ctx)
	}
	return textos.CuentasOauthPerderanAcceso.T(ctx, int(users))
}

// OAuthAppRow es una aplicación de la lista.
type OAuthAppRow struct {
	ID           uuid.UUID
	Name         string
	ClientID     string
	Confidential bool
	Users        int32
	HasLogo      bool
}

// OAuthAppsVM es la lista de aplicaciones de un dueño y el formulario para crear otra.
type OAuthAppsVM struct {
	vbase.Page
	Base       string // dirección de la lista
	Rows       []OAuthAppRow
	Form       OAuthAppForm
	Scopes     []OAuthScopeOpt
	Secret     string
	SecretName string
	Err        string
}

// OAuthAppVM es la pantalla de una aplicación.
type OAuthAppVM struct {
	vbase.Page
	Base       string // dirección de la lista; la aplicación está en Base/{id}
	Back       string
	App        store.OauthApp
	Users      int32
	Form       OAuthAppForm
	Scopes     []OAuthScopeOpt
	Secret     string
	SecretName string
	AuthURL    string
	TokenURL   string
	Err        string
	OrgName    string
}

// OrgAppsVM es la pantalla de aplicaciones de una organización.
type OrgAppsVM struct {
	vbase.OrgVM
	Base       string
	Policy     oauthsrv.OrgPolicy
	Rows       []OAuthAppRow
	Form       OAuthAppForm
	Scopes     []OAuthScopeOpt
	Secret     string
	SecretName string
	Err        string
	ClientID   string // lo escrito al aprobar, para no perderlo ante un error
	Installed  []InstalledRow
}
