package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ScimVM es la pantalla Aprovisionamiento SCIM.
type ScimVM struct {
	vbase.OrgVM
	Base       string // /orgs/{org}/seguridad/scim
	BaseURL    string // la URL que se pega en el proveedor
	Tokens     []ScimTokenRow
	Events     []ScimEventRow
	Secret     string // token recién creado: se muestra una sola vez
	SecretName string
	Roles      []authz.Role
	TTLDays    []int
	Sync       accounts.IdentitySCIM
}

// ScimTokenRow es un token SCIM de la lista.
type ScimTokenRow struct {
	ID       uuid.UUID
	Name     string
	Role     authz.Role
	Expires  time.Time
	LastUsed time.Time
	LastIP   string // desde donde se usó por última vez
	Expired  bool
}

// ScimEventRow es un evento reciente de SCIM.
type ScimEventRow struct {
	At       time.Time
	Label    string
	Resource string
	Token    string
	IP       string
	Denied   bool
}
