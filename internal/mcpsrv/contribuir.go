package mcpsrv

// «Cómo contribuir» en MCP: lo que un agente lee antes de proponer un cambio.

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type contribInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textFromInput
	textInput
	restInput // corte.go
}

type contribFile struct {
	Key  string `json:"key"`
	Path string `json:"path"`
	From string `json:"from"`
	Text string `json:"text"`
}

func registerContributing(srv *mcp.Server, s *session) {
	add(srv, "contributing", "Cómo contribuir", "Guía, política de agentes, plantillas y quién puede proponer: míralo antes de proponer.", true, s.contributing)
	add(srv, "community_health", "Salud de comunidad", "Qué tiene y qué le falta a un proyecto para quien llega (descripción, licencia, guía, conducta, política de seguridad…) y en qué ruta añadirlo.", true, s.communityHealth)
}

type healthInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Template string `json:"template,omitempty" jsonschema:"readme, guia, conducta, seguridad, soporte, plantillas-issue o plantilla-propuesta: texto de partida"`
	License  string `json:"license,omitempty" jsonschema:"mit, apache-2.0, bsd-3-clause o isc: devuelve el texto de esa licencia, si al proyecto le falta"`
	textFromInput
	textInput
}

func (s *session) communityHealth(ctx context.Context, in healthInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var h struct {
		Standards []struct {
			Key      string `json:"key"`
			Template string `json:"template"`
			Label    string `json:"label"`
			Done     bool   `json:"done"`
			Detail   string `json:"detail"`
			AddAt    string `json:"add_at"`
			Setting  bool   `json:"setting"`
		} `json:"standards"`
		Pending bool `json:"pending"`
	}
	path := base + "/community-health"
	if in.License != "" {
		path, in.Template = path+"?license="+url.QueryEscape(in.License), "licencia"
	}
	if err := s.get(ctx, path, &h); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Template != "" {
		for _, x := range h.Standards {
			if x.Key == in.Template && x.Template != "" {
				if in.TextFrom != "" {
					return t.restOf(in.TextFrom, x.Key == "licencia", map[string]string{"template": x.Template})
				}
				t.line("Texto de partida para %s. Rellena los huecos antes de proponerlo:", x.AddAt)
				t.open()
				if x.Key == "licencia" { // entera y tal cual: Apache pasa de 11 000 caracteres
					t.longCode(x.Template, 0, 20000, "template")
				} else {
					t.longMarkdown(x.Template, 0, 6000, "template")
				}
				t.close()
				return t.finish(), nil
			}
		}
		if in.Template == "licencia" && in.License == "" {
			t.line("Di cuál con license: mit, apache-2.0, bsd-3-clause o isc.")
		} else {
			t.line("No hay texto de partida para eso: o ya está o no es un archivo con plantilla.")
		}
		return t.finish(), nil
	}
	t.line("%s · salud de comunidad", in.Project)
	if h.Pending {
		t.line("El tronco todavía se está leyendo: algo que sale como que falta puede estar.")
	}
	files := false
	for _, x := range h.Standards {
		switch {
		case x.Done && x.Detail != "":
			t.line("Tiene %s: %s", x.Label, t.inline(x.Detail, 200))
		case x.Done:
			t.line("Tiene %s", x.Label)
		case x.AddAt != "":
			files = true
			t.line("Falta %s: se añade en %s", x.Label, x.AddAt)
		case x.Setting && healthFix[x.Key] != "":
			t.line("Falta %s: ponlo con %s", x.Label, healthFix[x.Key])
		case x.Setting:
			t.line("Falta %s: se cambia en los ajustes del proyecto", x.Label)
		default:
			t.line("Falta %s", x.Label)
		}
	}
	if files {
		t.line("Un archivo se añade con write_files, con base el @N de la punta (trunk_status); con template=CLAVE esta herramienta da un texto de partida.")
	}
	return t.finish(), nil
}

// healthFix es la herramienta que pone cada estándar que no es un archivo.
var healthFix = map[string]string{
	"descripcion": "edit_project (description)",
	"temas":       "project_presentation (topics)",
	"discusiones": "edit_project (discussions=true)",
}

// howToPropose dice las herramientas para quien no entra directo en el proyecto.
const howToPropose = "No entras cambios directos: tu cambio va como propuesta. Pocos archivos: write_files sobre este proyecto (queda como propuesta) o propose_change con files. Un trabajo más largo: derive_project, cambia esa copia y propose_change aquí con source."

// openCapsView son los topes de abiertos a la vez, o cuántos tiene la cuenta.
type openCapsView struct{ Issues, Proposals, Discussions int }

// orgOpenCapLines son los topes de toda la organización, que valen además de los del proyecto.
func orgOpenCapLines(most openCapsView, mine *openCapsView) []string {
	out := openCapLines(most, mine)
	for i := range out {
		out[i] = "De toda la organización, entre todos sus proyectos: " + out[i]
	}
	return out
}

// openCapLines dice cada tope puesto y, si se sabe, cuánto lleva quien pregunta.
func openCapLines(most openCapsView, mine *openCapsView) []string {
	if mine == nil {
		mine = &openCapsView{Issues: -1, Proposals: -1, Discussions: -1}
	}
	var out []string
	for _, x := range []struct {
		what       string
		most, have int
	}{{"issues", most.Issues, mine.Issues}, {"propuestas", most.Proposals, mine.Proposals}, {"discusiones", most.Discussions, mine.Discussions}} {
		if x.most <= 0 {
			continue
		}
		line := fmt.Sprintf("Tope de %s abiertas a la vez para quien no es del proyecto: %d.", x.what, x.most)
		if x.what == "issues" {
			line = fmt.Sprintf("Tope de issues abiertos a la vez para quien no es del proyecto: %d.", x.most)
		}
		if x.have >= 0 {
			line += fmt.Sprintf(" Tú y tus agentes tienen %d.", x.have)
		}
		out = append(out, line)
	}
	return out
}

func (s *session) contributing(ctx context.Context, in contribInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var c struct {
		ProposalsWho          string        `json:"proposals_who"`
		RequiresAcceptedIssue bool          `json:"requires_accepted_issue"`
		Files                 []contribFile `json:"files"`
		Templates             []struct {
			Template, Name, About, Path, From, Body string
		} `json:"templates"`
		DiscussionTemplates []struct {
			Category, Path, From, Body string
		} `json:"discussion_templates"`
		FirstTime     bool         `json:"first_time"`
		Route         string       `json:"route"`
		Welcome       *contribFile `json:"welcome"`
		Participation struct {
			Limits []struct {
				Scope, Kind string
				Until       time.Time
			} `json:"limits"`
			OpenCaps    *openCapsView `json:"open_caps"`
			OrgOpenCaps *openCapsView `json:"org_open_caps"`
			You         *struct {
				Comment, Propose, Discussion bool
				Why                          []string
				Open                         *openCapsView
				OrgOpen                      *openCapsView `json:"org_open"`
			} `json:"you"`
		} `json:"participation"`
	}
	if err := s.get(ctx, base+"/contributing", &c); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		texts := map[string]string{}
		if c.Welcome != nil {
			texts["welcome"] = c.Welcome.Text
		}
		for _, f := range c.Files {
			texts["file:"+f.Key] = f.Text
		}
		for i, tpl := range c.Templates {
			texts["template"+strconv.Itoa(i)] = tpl.Body
		}
		for i, tpl := range c.DiscussionTemplates {
			texts["discussion"+strconv.Itoa(i)] = tpl.Body
		}
		return t.restOf(in.TextFrom, false, texts)
	}
	t.line("%s · quién puede proponer: %s", in.Project, c.ProposalsWho)
	if c.Route == "propose" {
		t.line("%s", howToPropose)
	}
	if c.RequiresAcceptedIssue {
		t.line("Una propuesta necesita un issue aceptado.")
	}
	for _, l := range c.Participation.Limits {
		where := "del proyecto"
		if l.Scope == "org" {
			where = "de la organización"
		}
		t.line("Límite de interacción %s (%s) hasta %s.", where, t.inline(l.Kind, 30), l.Until.UTC().Format(time.RFC3339))
	}
	if m := c.Participation.OpenCaps; m != nil {
		var mine *openCapsView
		if y := c.Participation.You; y != nil {
			mine = y.Open
		}
		for _, line := range openCapLines(*m, mine) {
			t.line("%s", line)
		}
	}
	if m := c.Participation.OrgOpenCaps; m != nil {
		var mine *openCapsView
		if y := c.Participation.You; y != nil {
			mine = y.OrgOpen
		}
		for _, line := range orgOpenCapLines(*m, mine) {
			t.line("%s", line)
		}
	}
	if y := c.Participation.You; y != nil && len(y.Why) > 0 {
		si := map[bool]string{true: "sí", false: "no"}
		t.line("Ahora puedes: comentar %s, proponer %s, abrir discusiones %s.", si[y.Comment], si[y.Propose], si[y.Discussion])
		for _, w := range y.Why {
			t.line("%s", t.inline(w, 600))
		}
	}
	if len(c.Files) == 0 {
		t.line("El proyecto no tiene guía ni política de agentes.")
	}
	show := func(id, label string, f contribFile) {
		from := ""
		if f.From != "" {
			from = " (heredado de " + f.From + ")"
		}
		t.line("\n%s%s:", label, from)
		t.open()
		t.line("archivo: %s", t.inline(f.Path, 200))
		t.longMarkdown(f.Text, 0, 6000, id)
		t.close()
	}
	labels := map[string]string{"guia": "Guía para contribuir", "agentes": "Política de agentes", "conducta": "Código de conducta", "seguridad": "Seguridad", "soporte": "Soporte"}
	if c.FirstTime {
		t.line("Es tu primera contribución a este proyecto.")
	}
	if c.Welcome != nil {
		show("welcome", "Saludo del proyecto a quien llega", *c.Welcome)
	}
	for _, f := range c.Files {
		show("file:"+f.Key, labels[f.Key], f)
	}
	// Con varias, cada texto va más corto para que la respuesta quepa.
	limit := 6000
	if len(c.Templates) > 1 {
		limit = 1000
	}
	for i, tpl := range c.Templates {
		t.line("\nPlantilla de propuesta, template=%s:", oneLine(t.path(tpl.Template), 100))
		t.open()
		t.line("%s. %s", t.inline(tpl.Name, 120), t.inline(tpl.About, 300))
		if tpl.From != "" {
			t.line("heredada de %s", t.inline(tpl.From, 120))
		}
		t.line("archivo: %s", t.inline(tpl.Path, 200))
		t.longMarkdown(tpl.Body, 0, limit, "template"+strconv.Itoa(i))
		t.close()
	}
	// Igual que arriba: con varias, cada una va más corta.
	limit = 6000
	if len(c.DiscussionTemplates) > 1 {
		limit = 1000
	}
	for i, tpl := range c.DiscussionTemplates {
		t.line("\nPlantilla de discusión, category=%s:", oneLine(t.path(tpl.Category), 100))
		t.open()
		t.line("archivo: %s", t.inline(tpl.Path, 200))
		if tpl.From != "" {
			t.line("heredada de %s", oneLine(t.path(tpl.From), 100))
		}
		t.longMarkdown(tpl.Body, 0, limit, "discussion"+strconv.Itoa(i))
		t.close()
	}
	return t.finish(), nil
}
