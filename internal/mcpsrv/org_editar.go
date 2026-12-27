package mcpsrv

// Cambiar lo que una organización enseña de sí misma. Lo decide /api/v1: org.profile marcado y, si es un agente, su
// responsable dueño.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgLinkInput struct {
	Label string `json:"label"`
	URL   string `json:"url" jsonschema:"dirección https"`
}

type orgEditInput struct {
	Org          string          `json:"org" jsonschema:"organización (nombre corto)"`
	Name         *string         `json:"name,omitempty" jsonschema:"nombre visible"`
	Description  *string         `json:"description,omitempty" jsonschema:"una línea de hasta 280 caracteres"`
	Website      *string         `json:"website,omitempty" jsonschema:"sitio; vacío lo quita"`
	Links        *[]orgLinkInput `json:"links,omitempty" jsonschema:"la lista entera de enlaces, hasta 5; [] los quita"`
	Readme       *string         `json:"readme,omitempty" jsonschema:"presentación en markdown; con proyecto perfil se cambia ahí"`
	MemberReadme *string         `json:"member_readme,omitempty" jsonschema:"texto en markdown que solo ven los miembros"`
	Pins         *[]string       `json:"pins,omitempty" jsonschema:"la lista entera de proyectos fijados, org/proyecto, hasta 6; [] los quita"`
	Location     *string         `json:"location,omitempty" jsonschema:"lugar; vacío lo quita"`
	ContactEmail *string         `json:"contact_email,omitempty" jsonschema:"correo que se publica en la página; vacío lo quita"`
	ETag         string          `json:"etag,omitempty" jsonschema:"el etag que dio org_page: si la página cambió desde entonces, no se escribe"`
}

func registerOrgEdit(srv *mcp.Server, s *session) {
	add(srv, "edit_org_page", "Cambiar la página de una organización", "Cambia el nombre visible, la descripción, el sitio, los enlaces, los proyectos fijados o la presentación de una organización; solo lo que mandes. Solo si te lo pidieron. Pide org.profile.", false, s.editOrgPage)
}

func (s *session) editOrgPage(ctx context.Context, in orgEditInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	for field, v := range map[string]*string{"name": in.Name, "description": in.Description, "website": in.Website, "readme": in.Readme, "member_readme": in.MemberReadme, "location": in.Location, "contact_email": in.ContactEmail} {
		if v != nil {
			body[field] = *v
		}
	}
	if in.Links != nil {
		body["links"] = *in.Links
	}
	if in.Pins != nil {
		body["pins"] = *in.Pins
	}
	if len(body) == 0 {
		return "", errors.New("di qué cambiar: name, description, website, location, contact_email, links, readme, member_readme o pins")
	}
	if err := s.call(ifMatch(ctx, in.ETag), http.MethodPatch, base+"/profile", body, nil); err != nil {
		return "", staleError(err, "org_page")
	}
	return s.dice("Guardada la página de ") + in.Org + ".", nil
}
