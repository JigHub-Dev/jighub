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
	// Expired: caducó sin contestar. AccessValue es AccessUntil como lo pide el formulario, para volver a invitar.
	Expired     bool
	AccessValue string
	// Solo para quien la contesta.
	OrgSlug, OrgName, Project, By string
}
