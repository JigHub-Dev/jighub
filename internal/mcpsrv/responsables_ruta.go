package mcpsrv

// path_owners: quién revisa una ruta. Es GET …/path-owners, con sus permisos.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pathOwnersInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta de un archivo, exista ya o no"`
	Ref     uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N cuyo CODEOWNERS se lee; sin él, la punta"`
}

func registerPathOwners(srv *mcp.Server, s *session) {
	add(srv, "path_owners", "Quién revisa una ruta", "Responsables (CODEOWNERS) y zonas protegidas de una ruta: si tu cambio esperará a una persona.", true, s.pathOwners)
}

func (s *session) pathOwners(ctx context.Context, in pathOwnersInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», la ruta del archivo")
	}
	q := url.Values{"path": {in.Path}}
	if in.Ref > 0 {
		q.Set("ref", strconv.FormatUint(in.Ref, 10))
	}
	var d struct {
		Tx         uint64 `json:"tx"`
		Codeowners bool   `json:"has_codeowners"`
		Unread     string `json:"unread_reason"`
		Owners     []struct {
			User string `json:"user"`
		} `json:"owners"`
		Pattern      string   `json:"pattern"`
		Line         int      `json:"line"`
		Zones        []string `json:"zones"`
		ZonesUnknown bool     `json:"zones_unknown"`
	}
	if err := s.get(ctx, base+"/path-owners?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case !d.Codeowners:
		t.line("En @%d el proyecto no tiene CODEOWNERS.", d.Tx)
	case d.Unread != "":
		t.line("En @%d CODEOWNERS no se pudo leer entero: no se sabe quién responde.", d.Tx)
	case len(d.Owners) == 0:
		t.line("En @%d CODEOWNERS no da responsable a esa ruta.", d.Tx)
	default:
		t.line("Responsables en @%d (CODEOWNERS, línea %d):", d.Tx, d.Line)
		t.open()
		for _, o := range d.Owners {
			t.line("- %s", t.inline(o.User, 120))
		}
		t.line("Regla: %s", t.inline(d.Pattern, 300))
		t.close()
	}
	switch {
	case d.ZonesUnknown:
		t.line("No se pudo saber si está en una zona protegida: cuenta con que puede estarlo.")
	case len(d.Zones) > 0:
		t.line("Está en una zona protegida: un cambio que la toque espera la aprobación de una persona.")
		t.open()
		t.line("%s", t.inline(strings.Join(d.Zones, ", "), 300))
		t.close()
	default:
		t.line("No está en ninguna zona protegida.")
	}
	return t.finish(), nil
}
