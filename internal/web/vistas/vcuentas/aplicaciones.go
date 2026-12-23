package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// AppLine es una aplicación en una lista del directorio.
type AppLine struct {
	ClientID string
	Name     string
	Summary  string
	Category string
	Owner    string
	HasLogo  bool
	Third    bool
}

// ScopeWhy es un permiso con el motivo que da la aplicación.
type ScopeWhy struct {
	oauthsrv.ScopeInfo
	Why string
}

// paragraphs parte la explicación en párrafos por las líneas en blanco.
func paragraphs(text string) []string {
	var out []string
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DirectoryVM es /aplicaciones.
type DirectoryVM struct {
	vbase.Page
	Query      string
	Category   string
	Categories []oauthsrv.Category
	Rows       []AppLine
	Prev, Next string // direcciones; vacías si no hay
}

// AppCardVM es la ficha pública.
type AppCardVM struct {
	vbase.Page
	Card      oauthsrv.Card
	Line      AppLine
	Scopes    []ScopeWhy
	Blocked   []oauthsrv.OrgChoice // organizaciones de la persona donde hay que pedirla
	Requested map[uuid.UUID]bool
}

// InstallOrg es una organización en la que la persona puede instalar.
type InstallOrg struct {
	ID         uuid.UUID
	Slug, Name string
}

// InstallVM es la pantalla de instalar.
type InstallVM struct {
	vbase.Page
	Card     oauthsrv.Card
	Line     AppLine
	Scopes   []ScopeWhy
	Orgs     []InstallOrg
	Org      *InstallOrg // nil: en la cuenta
	Projects []vbase.ProjectOpt
	Some     bool
	Err      string
}

// ListingScope es un permiso de la aplicación y el motivo escrito.
type ListingScope struct {
	Scope, Label, Why string
}

// ListingVM es la pantalla de la ficha.
type ListingVM struct {
	vbase.Page
	Base       string // {lista}/{id}
	App        store.OauthApp
	Card       oauthsrv.Card
	Scopes     []ListingScope
	Categories []oauthsrv.Category
	Err        string
}

// ReviewItem es una ficha que espera visto bueno.
type ReviewItem struct {
	Card   oauthsrv.Card
	Owner  string
	Scopes []ScopeWhy
}

// AdminAppsVM es /admin/aplicaciones.
type AdminAppsVM struct {
	vbase.Page
	Queue     []ReviewItem
	Withdrawn []oauthsrv.Withdrawn
}
