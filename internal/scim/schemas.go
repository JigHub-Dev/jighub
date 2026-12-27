package scim

// Documentos de descubrimiento: ServiceProviderConfig, ResourceTypes y Schemas (RFC 7643 §5 a §7, RFC 7644 §4).
// Describen solo lo que jighub hace: los atributos que guarda y las operaciones que acepta.

type attrDef struct {
	Name          string    `json:"name"`
	Type          string    `json:"type"`
	MultiValued   bool      `json:"multiValued"`
	Description   string    `json:"description"`
	Required      bool      `json:"required"`
	CaseExact     bool      `json:"caseExact"`
	Mutability    string    `json:"mutability"`
	Returned      string    `json:"returned"`
	Uniqueness    string    `json:"uniqueness"`
	SubAttributes []attrDef `json:"subAttributes,omitempty"`
}

func attr(name, typ, desc string, required bool, mutability, uniqueness string) attrDef {
	return attrDef{Name: name, Type: typ, Description: desc, Required: required, Mutability: mutability, Returned: "default", Uniqueness: uniqueness}
}

func multi(a attrDef) attrDef { a.MultiValued = true; return a }

func (h *Handler) schemaDocs(org string) []map[string]any {
	loc := func(id string) map[string]any {
		return map[string]any{"resourceType": "Schema", "location": h.base + scimPathPrefix + org + "/Schemas/" + id}
	}
	user := map[string]any{
		"schemas": []string{SchemaSchema}, "id": SchemaUser, "name": "User", "description": "Persona de la organización",
		"attributes": []attrDef{
			attr("userName", "string", "Nombre con el que el proveedor identifica a la persona (normalmente su correo). Único en la organización, sin distinguir mayúsculas.", true, "readWrite", "server"),
			attr("externalId", "string", "Identificador de la persona en el proveedor de identidad.", false, "readWrite", "server"),
			attr("displayName", "string", "Nombre para mostrar. Solo se cambia en las cuentas que SCIM creó.", false, "readWrite", "none"),
			{Name: "name", Type: "complex", Description: "Nombre. jighub guarda uno solo (formatted).", Mutability: "readWrite", Returned: "default", Uniqueness: "none",
				SubAttributes: []attrDef{attr("formatted", "string", "Nombre completo.", false, "readWrite", "none")}},
			attr("nickName", "string", "Nombre de cuenta en jighub (@usuario).", false, "readOnly", "none"),
			multi(attrDef{Name: "emails", Type: "complex", Description: "Correo. jighub guarda uno. Solo se cambia en las cuentas que SCIM creó.", Mutability: "readWrite", Returned: "default", Uniqueness: "none",
				SubAttributes: []attrDef{attr("value", "string", "Dirección.", false, "readWrite", "none"), attr("type", "string", "Siempre work.", false, "readOnly", "none"), attr("primary", "boolean", "Siempre true.", false, "readOnly", "none")}}),
			attr("active", "boolean", "false quita el acceso a la organización (la cuenta y sus datos se conservan); true lo devuelve con el rol que tenía.", false, "readWrite", "none"),
			multi(attrDef{Name: "roles", Type: "complex", Description: "Rol en la organización: reader, contributor o maintainer. Nunca owner.", Mutability: "readWrite", Returned: "default", Uniqueness: "none",
				SubAttributes: []attrDef{attr("value", "string", "reader, contributor o maintainer.", false, "readWrite", "none"), attr("primary", "boolean", "Siempre true.", false, "readOnly", "none")}}),
		},
		"meta": loc(SchemaUser),
	}
	group := map[string]any{
		"schemas": []string{SchemaSchema}, "id": SchemaGroup, "name": "Group", "description": "Equipo de la organización",
		"attributes": []attrDef{
			attr("displayName", "string", "Nombre del equipo. Único en la organización, sin distinguir mayúsculas.", true, "readWrite", "server"),
			attr("externalId", "string", "Identificador del grupo en el proveedor de identidad.", false, "readWrite", "server"),
			multi(attrDef{Name: "members", Type: "complex", Description: "Personas del equipo. Deben ser miembros activos de la organización.", Mutability: "readWrite", Returned: "default", Uniqueness: "none",
				SubAttributes: []attrDef{attr("value", "string", "id del usuario.", false, "immutable", "none"), attr("display", "string", "Nombre.", false, "readOnly", "none"), attr("type", "string", "Siempre User.", false, "readOnly", "none")}}),
		},
		"meta": loc(SchemaGroup),
	}
	return []map[string]any{user, group}
}

func (h *Handler) resourceTypeDocs(org string) []map[string]any {
	loc := func(id string) map[string]any {
		return map[string]any{"resourceType": "ResourceType", "location": h.base + scimPathPrefix + org + "/ResourceTypes/" + id}
	}
	return []map[string]any{
		{"schemas": []string{SchemaResType}, "id": "User", "name": "User", "endpoint": "/Users", "description": "Personas de la organización", "schema": SchemaUser, "meta": loc("User")},
		{"schemas": []string{SchemaResType}, "id": "Group", "name": "Group", "endpoint": "/Groups", "description": "Equipos de la organización", "schema": SchemaGroup, "meta": loc("Group")},
	}
}

func (h *Handler) configDoc(org string) map[string]any {
	return map[string]any{
		"schemas":        []string{SchemaConfig},
		"patch":          map[string]any{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": maxPageSize},
		"changePassword": map[string]any{"supported": false},
		"sort":           map[string]any{"supported": false},
		"etag":           map[string]any{"supported": true},
		"authenticationSchemes": []map[string]any{{
			"type": "oauthbearertoken", "name": "Token SCIM",
			"description": "Token de portador jh_scim_… creado en Organización → Entrar y seguridad → Seguridad → Aprovisionamiento SCIM. Solo vale en esta organización.",
			"specUri":     "https://www.rfc-editor.org/info/rfc6750", "primary": true,
		}},
		"meta": map[string]any{"resourceType": "ServiceProviderConfig", "location": h.base + scimPathPrefix + org + "/ServiceProviderConfig"},
	}
}
