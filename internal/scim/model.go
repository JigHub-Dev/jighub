package scim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// Esquemas y nombres de SCIM (RFC 7643 y 7644).
const (
	SchemaUser       = "urn:ietf:params:scim:schemas:core:2.0:User"
	SchemaGroup      = "urn:ietf:params:scim:schemas:core:2.0:Group"
	SchemaList       = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	SchemaPatch      = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	SchemaError      = "urn:ietf:params:scim:api:messages:2.0:Error"
	SchemaConfig     = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	SchemaResType    = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	SchemaSchema     = "urn:ietf:params:scim:schemas:core:2.0:Schema"
	ContentType      = "application/scim+json; charset=utf-8"
	maxPageSize      = 200
	defaultPageSize  = 100
	timeLayout       = time.RFC3339
	etagHexLen       = 16
	maxRequestBytes  = 4 << 20
	scimPathPrefix   = "/scim/v2/"
	resourceUsers    = "Users"
	resourceGroups   = "Groups"
	resourceTypesDoc = "ResourceTypes"
	schemasDoc       = "Schemas"
	configDoc        = "ServiceProviderConfig"
)

type meta struct {
	ResourceType string `json:"resourceType"`
	Created      string `json:"created,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	Location     string `json:"location"`
	Version      string `json:"version,omitempty"`
}

type nameOut struct {
	Formatted string `json:"formatted"`
}

type multiOut struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary bool   `json:"primary"`
}

type userOut struct {
	Schemas     []string   `json:"schemas"`
	ID          string     `json:"id"`
	ExternalID  string     `json:"externalId,omitempty"`
	UserName    string     `json:"userName"`
	Name        *nameOut   `json:"name,omitempty"`
	DisplayName string     `json:"displayName"`
	NickName    string     `json:"nickName,omitempty"`
	Emails      []multiOut `json:"emails,omitempty"`
	Active      bool       `json:"active"`
	Roles       []multiOut `json:"roles,omitempty"`
	Meta        meta       `json:"meta"`
}

type memberOut struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
	Ref     string `json:"$ref,omitempty"`
	Type    string `json:"type,omitempty"`
}

type groupOut struct {
	Schemas     []string    `json:"schemas"`
	ID          string      `json:"id"`
	ExternalID  string      `json:"externalId,omitempty"`
	DisplayName string      `json:"displayName"`
	Members     []memberOut `json:"members,omitempty"`
	Meta        meta        `json:"meta"`
}

// etagOf resume lo que el proveedor puede ver de un recurso en una etiqueta débil: cambia si cambia cualquiera de sus datos.
func etagOf(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return `W/"` + hex.EncodeToString(h[:])[:etagHexLen] + `"`
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeLayout)
}

func userETag(u accounts.ScimUser) string {
	return etagOf(u.ID.String(), u.UserName, u.ExternalID, u.DisplayName, u.Email, u.Role, fmt.Sprint(u.Active), fmt.Sprint(u.Modified.UnixNano()))
}

func groupETag(g accounts.ScimGroup) string {
	ids := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		ids = append(ids, m.ID.String())
	}
	sort.Strings(ids)
	return etagOf(g.ID.String(), g.Name, g.ExternalID, strings.Join(ids, ","))
}

func (h *Handler) location(org, kind string, id uuid.UUID) string {
	return h.base + scimPathPrefix + org + "/" + kind + "/" + id.String()
}

func (h *Handler) userJSON(org string, u accounts.ScimUser) userOut {
	out := userOut{
		Schemas: []string{SchemaUser}, ID: u.ID.String(), ExternalID: u.ExternalID, UserName: u.UserName,
		Name: &nameOut{Formatted: u.DisplayName}, DisplayName: u.DisplayName, NickName: u.Handle, Active: u.Active,
		Meta: meta{ResourceType: "User", Created: stamp(u.Created), LastModified: stamp(u.Modified), Location: h.location(org, resourceUsers, u.ID), Version: userETag(u)},
	}
	if u.Email != "" {
		out.Emails = []multiOut{{Value: u.Email, Type: "work", Primary: true}}
	}
	if u.Role != "" {
		out.Roles = []multiOut{{Value: u.Role, Primary: true}}
	}
	return out
}

func (h *Handler) groupJSON(org string, g accounts.ScimGroup, withMembers bool) groupOut {
	out := groupOut{
		Schemas: []string{SchemaGroup}, ID: g.ID.String(), ExternalID: g.ExternalID, DisplayName: g.Name,
		Meta: meta{ResourceType: "Group", Created: stamp(g.Created), Location: h.location(org, resourceGroups, g.ID), Version: groupETag(g)},
	}
	if withMembers {
		out.Members = []memberOut{} // un grupo vacío lleva members: []
		for _, m := range g.Members {
			out.Members = append(out.Members, memberOut{Value: m.ID.String(), Display: m.Display, Type: "User", Ref: h.location(org, resourceUsers, m.ID)})
		}
	}
	return out
}

// ---- cuerpos que manda el proveedor (POST y PUT) ----

type userBody struct {
	ExternalID  *string         `json:"externalId"`
	UserName    *string         `json:"userName"`
	DisplayName *string         `json:"displayName"`
	Name        *nameBody       `json:"name"`
	Emails      []multiValue    `json:"emails"`
	Active      json.RawMessage `json:"active"`
	Roles       []multiValue    `json:"roles"`
}

// UserInput lee el cuerpo de un POST o un PUT de usuario.
func UserInput(body []byte) (accounts.ScimUserInput, error) {
	var b userBody
	if err := json.Unmarshal(body, &b); err != nil {
		return accounts.ScimUserInput{}, syntax("El cuerpo no es un JSON válido.")
	}
	in := accounts.ScimUserInput{UserName: b.UserName, ExternalID: b.ExternalID}
	switch {
	case b.DisplayName != nil && strings.TrimSpace(*b.DisplayName) != "":
		in.DisplayName = b.DisplayName
	case b.Name != nil && b.Name.display() != "":
		d := b.Name.display()
		in.DisplayName = &d
	}
	if e := pickMulti(b.Emails); e != "" {
		in.Email = &e
	}
	if r := pickMulti(b.Roles); r != "" {
		in.Role = &r
	}
	if !isNull(b.Active) {
		v, err := rawBool(b.Active)
		if err != nil {
			return in, err
		}
		in.Active = &v
	}
	return in, nil
}

type groupBody struct {
	ExternalID  *string          `json:"externalId"`
	DisplayName *string          `json:"displayName"`
	Members     *json.RawMessage `json:"members"`
}

// GroupInput lee el cuerpo de un POST o un PUT de grupo. Sin «members» los miembros no cambian.
func GroupInput(body []byte) (accounts.ScimGroupInput, error) {
	var b groupBody
	// Un campo con un tipo equivocado no impide leer los demás (json sigue): se devuelve el error con la lista leída.
	bad := json.Unmarshal(body, &b)
	var wrongType *json.UnmarshalTypeError
	if bad != nil && !errors.As(bad, &wrongType) {
		return accounts.ScimGroupInput{}, syntax("El cuerpo no es un JSON válido.")
	}
	in := accounts.ScimGroupInput{DisplayName: b.DisplayName, ExternalID: b.ExternalID}
	if b.Members != nil {
		ids, rejected, err := memberIDs(*b.Members)
		if err != nil {
			return in, err
		}
		if ids == nil {
			ids = []uuid.UUID{}
		}
		in.SetMembers, in.Rejected = &ids, rejected
	}
	if bad != nil {
		return in, syntax("Un campo del grupo no tiene el tipo que se espera.")
	}
	return in, nil
}
