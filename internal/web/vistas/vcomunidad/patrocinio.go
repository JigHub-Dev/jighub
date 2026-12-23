package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// TierVM es un nivel de una página de patrocinio.
type TierVM struct {
	ID          string
	Name        string
	Description string
	Amount      string // «5,00 EUR»
	Input       string // «5,00»
}

// MineVM es el compromiso vigente de quien mira con esta página.
type MineVM struct {
	ID       string
	Tier     string
	Amount   string
	Period   string
	Privacy  string
	Since    time.Time
	Provider string
}

// SponsorPageVM es la página pública de patrocinio.
type SponsorPageVM struct {
	vbase.Page
	Name        string
	Handle      string // «@ana» o la organización
	ProfileHref string
	Action      string
	Headline    string
	Body        string
	Currency    string
	Tiers       []TierVM
	List        vbase.SponsorListVM
	LoggedIn    bool
	CanSponsor  bool
	Why         string // por qué no puede, si no puede
	Mine        *MineVM
	ManageHref  string // enlace a gestionar la propia página
}

// TierRowVM es una fila del formulario de niveles (siempre hay sponsorFormRows filas, las vacías para añadir).
type TierRowVM struct {
	N           int
	Name        string
	Amount      string
	Description string
}

// SponsorRowVM es un compromiso en una lista de ajustes.
type SponsorRowVM struct {
	ID        string
	Who       string // a quién (compromisos hechos) o quién (recibidos)
	WhoHref   string
	Tier      string
	Amount    string
	Period    string
	Privacy   string
	Simulated bool
	Cancelled bool
	At        time.Time
	Message   string
}

// SponsorSettingsVM es la pantalla de gestión de una página de patrocinio, de una persona o de una organización.
type SponsorSettingsVM struct {
	vbase.Page
	Owner      string // «tu página» o «la página de Acme»
	IsOrg      bool
	OrgPrivate bool // una organización privada no puede activar la página
	Action     string
	PublicHref string
	Exists     bool
	Active     bool
	Headline   string
	Body       string
	Currency   string
	Currencies []string
	Rows       []TierRowVM
	Received   []SponsorRowVM
	Made       []SponsorRowVM
	Org        *vbase.OrgVM // la organización, en /orgs/{org}/patrocinio
}
