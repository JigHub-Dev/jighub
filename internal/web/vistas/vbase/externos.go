package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/authz"
	"time"
)

// OutsideVM es la pestaña «Colaboradores externos».
type OutsideVM struct {
	OrgVM
	Rows    []OutsideRow
	Invites []OutsideInvite
	PageNum int
	More    bool
}

// OutsideRow es una cuenta externa. Note dice de quién responde un agente.
type OutsideRow struct {
	UserID   uuid.UUID
	Handle   string
	Name     string
	Note     string
	Agent    bool
	Disabled bool
	Access   []OutsideAccessRow
	Left     []LeftItem // lo que deja puesto en la organización si se le quita todo (dejado.go)
}

// OutsideAccessRow es un rol a su nombre en un proyecto.
type OutsideAccessRow struct {
	RoleID  uuid.UUID
	Project string
	Href    string
	Role    authz.Role
	Since   time.Time
	By      string
	Expires string // el día en que caduca, ya escrito; vacío si no caduca
}

// OutsideInvite es un enlace o una invitación por nombre a un proyecto que aún no dio acceso.
type OutsideInvite struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Project   string
	ByName    bool // invitación a una cuenta; si no, un enlace
	Handle    string
	Agent     bool
	Note      string
	CreatedBy string
	Claimed   string
	Role      authz.Role
	Expires   time.Time
	// AccessUntil es el día en que caducará el acceso que dará; vacío si no caduca.
	AccessUntil string
}
