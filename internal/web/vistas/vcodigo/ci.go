package vcodigo

import (
	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/citrust"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// CIVM es el cuerpo de las dos pantallas de identidad de CI.
type CIVM struct {
	Base      string // dirección de la pantalla, sin barra final
	Project   *store.Project
	Org       store.Organization
	Policies  []CIPolicyRow
	Agents    []string
	Events    []CIEventRow
	Issuers   []citrust.Issuer
	Perms     []CIPermOpt
	Val       map[string]string // lo escrito en el formulario de alta si falló
	ValPerms  map[string]bool
	Test      *accounts.CITestResult
	HubURL    string // dirección pública de esta instalación: la audiencia sugerida
	Audience  string
	TokenURL  string
	DPoP      bool
	GitHubYML string
	GitLabYML string
	TTLMax    int
	HasOrgTab bool // quien mira es dueño de la organización: enlace a la pantalla de la organización
	// AccessHref es Ajustes → Acceso del proyecto (donde se le da un rol al agente); vacío en la pantalla de la organización.
	AccessHref string
}

// ciVal es lo escrito en el formulario o, si no hay nada, el valor por defecto.
func ciVal(vm CIVM, key, def string) string {
	if v, ok := vm.Val[key]; ok && v != "" {
		return v
	}
	return def
}

// ciSecs dice si la opción de m minutos es la elegida: la escrita, o la máxima por defecto.
func ciSecs(vm CIVM, m int) bool {
	if v := vm.Val["segundos"]; v != "" {
		return v == strconv.Itoa(m*60)
	}
	return m*60 == vm.TTLMax
}

// CIPolicyRow es una política de la lista.
type CIPolicyRow struct {
	ID        uuid.UUID
	Name      string
	Issuer    string
	Kind      string
	KindLabel string
	Audience  string
	Agent     string
	Scope     string // «Todos los proyectos» o «proyecto»
	ScopeHref string
	Subjects  []string
	Extra     []string
	Perms     []string
	TTL       int
	Enabled   bool
	Inherited bool
	LastUsed  time.Time
	Expires   time.Time
	Stale     string // por qué no vale hasta confirmarla; vacío si vale
}

// CIPermOpt es un permiso que la política puede dar.
type CIPermOpt struct {
	Action  string
	Label   string
	Checked bool
}

// CIEventRow es un evento reciente.
type CIEventRow struct {
	At      time.Time
	Label   string
	Policy  string
	Subject string
	Denied  bool
}

type CiProjectVM struct {
	PS vbase.ProjectSettingsVM
	CI CIVM
}

type CiOrgVM struct {
	vbase.OrgVM
	CI CIVM
}
