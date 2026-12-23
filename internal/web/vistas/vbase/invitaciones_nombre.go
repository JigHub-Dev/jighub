package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/authz"
	"time"
)

// NamedInvite es una invitación pendiente, para quien la contesta o para quien la mandó.
type NamedInvite struct {
	ID      uuid.UUID
	Handle  string // a quién
	Agent   bool
	Role    authz.Role
	Expires time.Time
	// AccessUntil es el día en que caducará el acceso al proyecto, ya escrito; vacío si no caduca.
	AccessUntil string
	// Solo para quien la contesta.
	OrgSlug, OrgName, Project, By string
}
