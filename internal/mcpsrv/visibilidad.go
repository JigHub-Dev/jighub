package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/authz"
	"jighub/internal/enclaro"
)

type projectVisibilityInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Visibility string `json:"visibility" jsonschema:"public, internal o private"`
	// AllowSecrets confirma el aviso de claves antes de abrir.
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas que confirmas abrir pese al aviso de claves en la historia (422 possible_secret)"`
}

func registerProjectVisibility(srv *mcp.Server, s *session) {
	add(srv, "set_project_visibility", "Cambiar la visibilidad de un proyecto", "Cambia quién puede ver un proyecto; publicar deja el código a la vista de cualquiera: úsala solo si te lo pidieron. "+enclaro.AlHacerPublico+" Pide project.visibility (la marca la persona); no sirve con autorización OAuth.", false, s.setProjectVisibility)
}

// revealHint añade al aviso de claves antes de abrir un proyecto cómo confirmarlo, con todas las rutas (el mensaje solo nombra
// las primeras). Van como JSON: son texto del repositorio.
func revealHint(err error) error {
	var no *apiError
	var d struct {
		Paths []string `json:"paths"`
	}
	if !errors.As(err, &no) || no.Code != "possible_secret" || json.Unmarshal(no.Details, &d) != nil || len(d.Paths) == 0 {
		return err
	}
	paths, _ := json.Marshal(d.Paths)
	return fmt.Errorf("%w Solo si es lo que quieres, repite con allow_secrets: %s", err, paths)
}

func (s *session) setProjectVisibility(ctx context.Context, in projectVisibilityInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Org          string `json:"org"`
		Slug         string `json:"slug"`
		Visibility   string `json:"visibility"`
		URL          string `json:"url"`
		ClosingInJig bool   `json:"closing_in_jig"`
		ClosedInJig  bool   `json:"closed_in_jig"`
	}
	body := map[string]any{"visibility": in.Visibility}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	if err := s.call(ctx, http.MethodPut, path+"/visibility", body, &out); err != nil {
		return "", revealHint(err)
	}
	t := &text{}
	t.line(s.dice("%s/%s queda %s %s"), out.Org, out.Slug, enclaro.Visibilidad(out.Visibility), out.URL)
	if out.Visibility == authz.VisPublic {
		t.line("%s", enclaro.AlHacerPublico)
	}
	if out.ClosingInJig {
		t.line("%s", s.dice("En jig todavía se está cerrando; se reintenta solo."))
	}
	if out.ClosedInJig {
		t.line("%s", s.dice("En jig sigue cerrado: otra organización de esta instalación registró el mismo proyecto de jig y no lo tiene público."))
	}
	return t.finish(), nil
}
