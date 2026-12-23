package mcpsrv

// Ventanas de congelación por MCP: la API de …/freezes, con sus permisos.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listFreezesInput struct {
	textInput
	cursorInput
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"una organización: las que valen para todos sus proyectos; en lugar de project"`
}

type createFreezeInput struct {
	Project  string   `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org      string   `json:"org,omitempty" jsonschema:"una organización: congela todos sus proyectos; en lugar de project"`
	EndsAt   string   `json:"ends_at" jsonschema:"hasta cuándo, RFC 3339"`
	Reason   string   `json:"reason" jsonschema:"motivo: es lo que verá quien se encuentre la puerta cerrada"`
	StartsAt string   `json:"starts_at,omitempty" jsonschema:"desde cuándo, RFC 3339; sin él, desde ahora"`
	Trunk    string   `json:"trunk,omitempty" jsonschema:"un tronco; sin él, todo el proyecto"`
	Exempt   []string `json:"exempt,omitempty" jsonschema:"cuentas que pueden abrir un pase desde la web"`
	Weekly   bool     `json:"weekly,omitempty" jsonschema:"repetirla cada semana a la misma hora; dura como mucho 6 días"`
	idemInput
}

type endFreezeInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"una organización: quita una de las puestas para toda ella; en lugar de project"`
	ID      string `json:"id" jsonschema:"el id que dice list_freezes"`
}

type freezeOut struct {
	ID       string    `json:"id"`
	Trunk    string    `json:"trunk"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	Active   bool      `json:"active"`
	Weekly   bool      `json:"weekly"`
	FromOrg  bool      `json:"from_org"`
	Projects int       `json:"projects"` // en las de organización
	URL      string    `json:"url"`      // solo al ponerla
}

func registerFreezes(srv *mcp.Server, s *session) {
	add(srv, "list_freezes", "Congelaciones", "Congelaciones vigentes y próximas. Míralas antes de algo urgente.", true, s.listFreezes)
	addCreate(srv, "create_freeze", "Poner una congelación", "Congela un tronco, un proyecto u organización. Solo token de persona con project.settings (org: dueño y org.freeze).", s.createFreeze)
	add(srv, "end_freeze", "Quitar una congelación", "Quita una congelación antes de tiempo. Solo token de persona con project.settings (org: dueño y org.freeze).", false, s.endFreeze)
}

func (s *session) listFreezes(ctx context.Context, in listFreezesInput) (string, error) {
	base, err := freezeBase(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	var d page[freezeOut]
	if err := s.get(ctx, withCursor(base+"/freezes?limit=100", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay congelaciones puestas.")
		return t.finish(), nil
	}
	t.open()
	for _, f := range d.Data {
		what, state := "todo el proyecto", "programada"
		if f.Trunk != "" {
			what = "tronco " + t.inline(f.Trunk, 80)
		}
		if f.Active {
			state = "rige ahora"
		}
		if f.Weekly {
			state += ", cada semana"
		}
		if f.FromOrg {
			state += ", de la organización"
		}
		if f.Projects > 0 {
			state += ", en " + strconv.Itoa(f.Projects) + " proyectos"
		}
		t.line("- %s · %s · %s · %s a %s · %s", f.ID, state, what, f.StartsAt.UTC().Format(time.RFC3339), f.EndsAt.UTC().Format(time.RFC3339), t.inline(f.Reason, 500))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}

// freezeBase es la ruta de quien se congela: el proyecto, o la organización si viene.
func freezeBase(project, org string) (string, error) {
	if org != "" {
		return "/api/v1/orgs/" + url.PathEscape(org), nil
	}
	return projectPath(project)
}

func (s *session) createFreeze(ctx context.Context, in createFreezeInput) (string, error) {
	base, err := freezeBase(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{"ends_at": in.EndsAt, "reason": in.Reason, "trunk": in.Trunk, "exempt": in.Exempt, "weekly": in.Weekly}
	if in.StartsAt != "" {
		body["starts_at"] = in.StartsAt
	}
	var f freezeOut
	if err := s.call(ctx, http.MethodPost, base+"/freezes", body, &f); err != nil {
		return "", err
	}
	said := "Congelación puesta: " + f.ID + ", hasta " + f.EndsAt.UTC().Format(time.RFC3339) + "."
	if f.URL != "" {
		said += "\n" + oneLine(f.URL, 300)
	}
	return said, nil
}

func (s *session) endFreeze(ctx context.Context, in endFreezeInput) (string, error) {
	base, err := freezeBase(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	if in.ID == "" {
		return "", errors.New("falta el id de la ventana")
	}
	return "Congelación quitada.", s.call(ctx, http.MethodDelete, base+"/freezes/"+url.PathEscape(in.ID), nil, nil)
}
