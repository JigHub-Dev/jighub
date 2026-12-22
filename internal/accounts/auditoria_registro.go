package accounts

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// AuditLine es un hecho de la auditoría tal como sale de jighub: en la exportación y en el envío continuo
// (internal/auditstream), con las mismas claves.
type AuditLine struct {
	ID                                   int64
	At                                   time.Time
	Org, Actor, ActorKind, Action        string
	ResourceKind, ResourceID, Result, IP string
	Detail                               []byte // JSON
	OnBehalfOf, TokenID                  *uuid.UUID
}

// Record son los campos del hecho. Quien llama ya censuró Detail y ResourceID.
func (l AuditLine) Record() map[string]any {
	rec := map[string]any{"id": l.ID, "at": l.At.UTC().Format(time.RFC3339), "org": l.Org, "actor": l.Actor, "actor_kind": l.ActorKind, "action": l.Action,
		"resource_kind": l.ResourceKind, "resource_id": l.ResourceID, "result": l.Result, "ip": l.IP, "detail": json.RawMessage(l.Detail)}
	if l.OnBehalfOf != nil {
		rec["on_behalf_of"] = l.OnBehalfOf.String()
	}
	if l.TokenID != nil {
		rec["token_id"] = l.TokenID.String()
	}
	return rec
}

// RedactText oculta en un texto suelto lo que parezca un secreto, con la misma regla que la pantalla y la exportación.
func RedactText(s string) string { return redactText(s) }
