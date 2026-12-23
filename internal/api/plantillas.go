package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/nombres"
	"jighub/internal/store"
)

// Plantillas de issue: listarlas y abrir con una, con la misma validación que la web. Un proyecto que cerró el issue en
// blanco solo admite abrir así.

type issueTemplateJSON struct {
	Template    string   `json:"template"` // lo que va en `template` al abrir
	Name        string   `json:"name"`
	About       string   `json:"about"`
	TitlePrefix string   `json:"title_prefix"`
	Kind        string   `json:"kind"`
	Type        string   `json:"type,omitempty"` // tipo de issue que fija
	Labels      []string `json:"labels"`
	Assignees   []string `json:"assignees"`
	Body        string   `json:"body"` // texto inicial de `body`; vacío con formulario
	// Instructions es el texto informativo del formulario (`markdown`), el que la web enseña entre los campos.
	Instructions string                   `json:"instructions,omitempty"`
	Fields       []issueTemplateFieldJSON `json:"fields"`
}

type issueTemplateFieldJSON struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"` // input | textarea | dropdown | checkboxes
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Required    bool     `json:"required"`
	Options     []string `json:"options"`
	Multiple    bool     `json:"multiple"`
	// RequiredOptions: casillas que hay que mandar marcadas. Value: lo que la web trae puesto; por API se manda en `fields`
	// como cualquier respuesta, o no va.
	RequiredOptions []string `json:"required_options"`
	Value           string   `json:"value"`
	Placeholder     string   `json:"placeholder,omitempty"` // el ejemplo que la web enseña dentro del campo vacío
}

type issueCatalogJSON struct {
	BlankEnabled bool                `json:"blank_enabled"` // false: abrir pide `template`
	Templates    []issueTemplateJSON `json:"templates"`
	// ContactLinks son los de `config.yml`: a dónde ir en lugar de abrir un issue. La web los pone junto al selector.
	ContactLinks []issueContactLinkJSON `json:"contact_links"`
	// InheritedFrom es «org/perfil» cuando las plantillas y `config.yml` son del proyecto `perfil` de la organización.
	InheritedFrom string `json:"inherited_from,omitempty"`
}

type issueContactLinkJSON struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	About string `json:"about"`
}

// issueNewIn es el cuerpo para abrir un issue. Con formulario, `fields` va por id de campo (un texto, o una lista en
// dropdown múltiple y checkboxes) y `body` no se manda.
type issueNewIn struct {
	Title     *string   `json:"title"`
	Body      *string   `json:"body,omitempty"`
	Kind      *string   `json:"kind,omitempty"`
	Labels    *[]string `json:"labels,omitempty"`
	Assignees *[]string `json:"assignees,omitempty"`
	Milestone *string   `json:"milestone,omitempty"` // título
	Type      *string   `json:"type,omitempty"`      // tipo de issue por nombre (con `project.land`)
	Estimate  *string   `json:"estimate,omitempty"`  // «3» o «M», según la escala del proyecto (con `project.land`)
	DueOn     *string   `json:"due_on,omitempty"`    // fecha límite AAAA-MM-DD (con `project.land`)
	// Parent y BlockedBy lo abren ya como sub-issue o con sus dependencias, del mismo proyecto (con `project.land`).
	Parent    *int           `json:"parent,omitempty"`
	BlockedBy *[]int         `json:"blocked_by,omitempty"`
	Template  *string        `json:"template,omitempty"`
	Fields    map[string]any `json:"fields,omitempty"`
	// FromComment abre el issue citando ese comentario o descripción del proyecto; `body` va detrás de la cita.
	FromComment string `json:"from_comment,omitempty"`
	// CopyOf copia ese issue del proyecto: lo que no se mande sale de él. No va con `from_comment`.
	CopyOf int `json:"copy_of,omitempty"`
}

// catalog es lo que el proyecto ofrece a quien llama: lo suyo o, si no trae nada, lo del proyecto `perfil` de su organización,
// siempre que lo pueda leer. Lo que devuelve lo comparten todas las peticiones (issues.LoadCatalog): no se modifica.
func (a *API) catalog(ctx context.Context, c caller, p store.Project) issues.Catalog {
	own := a.ownCatalog(ctx, p)
	if own.Own || nombres.SameProject(p.Slug, orgProfileProject) {
		return own
	}
	pr, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: p.OrgID, Slug: orgProfileProject})
	if err != nil || pr.ID == p.ID || pr.JigdDoubtMs != nil || !a.can(ctx, c, authz.ProjectRead, pr) {
		return own
	}
	org, err := a.d.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return own
	}
	return issues.Inherited(own, a.ownCatalog(ctx, pr), org.Slug+"/"+pr.Slug)
}

// ownCatalog es lo que trae el proyecto. Sin jigd, o si no contesta, las de fábrica (como la web).
func (a *API) ownCatalog(ctx context.Context, p store.Project) issues.Catalog {
	if a.t.JD == nil {
		return issues.DefaultCatalog()
	}
	cat, err := issues.LoadCatalog(ctx, a.t.JD, p)
	if err != nil {
		return issues.DefaultCatalog()
	}
	return cat
}

func (a *API) issueTemplates(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	cat := a.catalog(r.Context(), c, p)
	out := issueCatalogJSON{BlankEnabled: cat.BlankEnabled, InheritedFrom: cat.From, Templates: []issueTemplateJSON{}, ContactLinks: []issueContactLinkJSON{}}
	for _, l := range cat.Links {
		out.ContactLinks = append(out.ContactLinks, issueContactLinkJSON{Name: l.Name, URL: l.URL, About: l.About})
	}
	for _, t := range cat.Templates {
		j := issueTemplateJSON{Template: t.Slug, Name: t.Name, About: t.About, TitlePrefix: t.Title, Kind: t.Kind, Type: t.Type,
			Labels: append([]string{}, t.Labels...), Assignees: append([]string{}, t.Assignees...), Body: t.Body, Fields: []issueTemplateFieldJSON{}}
		for _, f := range t.Fields {
			if f.Answerable() {
				j.Fields = append(j.Fields, issueTemplateFieldJSON{ID: f.ID, Type: f.Type, Label: f.Label, Description: f.Description,
					Required: f.Required, Options: append([]string{}, f.Options...), Multiple: f.Multiple,
					RequiredOptions: append([]string{}, f.RequiredOptions...), Value: f.Value, Placeholder: f.Placeholder})
			} else {
				j.Instructions = strings.TrimSpace(j.Instructions + "\n\n" + f.Text)
			}
		}
		out.Templates = append(out.Templates, j)
	}
	ok(w, out)
}

// useTemplate aplica la plantilla pedida al issue que se va a crear: descripción compuesta, tipo, etiquetas y responsables.
// Responde el error y devuelve false si no se puede abrir así. `web` es la dirección del formulario en la web.
func (a *API) useTemplate(w http.ResponseWriter, r *http.Request, c caller, p store.Project, cp conv.Project, in issueNewIn, ci *issues.CreateInput, web string) bool {
	slug := ""
	if in.Template != nil {
		slug = strings.TrimSpace(*in.Template)
	}
	cat := a.catalog(r.Context(), c, p)
	// how es cómo ver qué pide cada plantilla, por cualquiera de los tres caminos; va en los «no» de abajo.
	how := func(chosen string) string {
		flag := ""
		if chosen != "" {
			flag = " --plantilla " + chosen
		}
		return " Qué pide cada una: `GET …/issue-templates` (MCP `issue_templates`; terminal `jh issue plantillas " + cp.OrgSlug + "/" + p.Slug + flag + "`)."
	}
	if slug == "" {
		if !cat.BlankEnabled {
			failDetails(w, http.StatusUnprocessableEntity, "template_required", "Este proyecto exige una plantilla para abrir issues: manda en `template` una de: "+templateNames(cat)+"."+how("")+" En la web: "+web,
				templateField(cat))
			return false
		}
		if len(in.Fields) > 0 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "`fields` pide `template`.", templateField(cat))
			return false
		}
		return true
	}
	t, found := issues.FindTemplate(cat.Templates, slug)
	if !found {
		failDetails(w, http.StatusUnprocessableEntity, "unknown_template", "El proyecto no tiene la plantilla «"+slug+"». Tiene: "+templateNames(cat)+"."+how(""),
			templateField(cat))
		return false
	}
	if !t.Form {
		if len(in.Fields) > 0 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Esta plantilla no tiene formulario: el texto va en `body`.",
				campoerr.Dato{Field: "fields", Expected: "nada: el texto va en body"})
			return false
		}
	} else {
		if in.Body != nil && *in.Body != "" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Esta plantilla tiene formulario: la descripción sale de `fields`, sin `body`.",
				campoerr.Dato{Field: "body", Expected: "nada: la descripción sale de fields"})
			return false
		}
		answers, problem := templateAnswers(t, in.Fields)
		if problem != "" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid_fields", problem+" El formulario tiene: "+strings.Join(formField(t, nil).Allowed, ", ")+"."+how(t.Slug), answersField(t, in.Fields))
			return false
		}
		body, errs := t.Compose(answers)
		if len(errs) > 0 {
			ids := make([]string, 0, len(errs))
			for id := range errs {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			failDetails(w, http.StatusUnprocessableEntity, "invalid_fields", fieldProblems(t, ids, errs)+how(t.Slug), formField(t, ids))
			return false
		}
		ci.Body = body
	}
	if ci.Kind == "" {
		ci.Kind = t.Kind
	}
	if len(t.Labels) > 0 {
		all, err := a.iss.Labels.Effective(r.Context(), cp)
		if err != nil {
			a.failIssue(w, err)
			return false
		}
		ci.LabelIDs = t.LabelIDs(all)
	}
	if len(t.Assignees) > 0 {
		people, err := a.iss.Issues.Candidates(r.Context(), cp)
		if err != nil {
			a.failIssue(w, err)
			return false
		}
		ci.Assignees = a.iss.Issues.CurrentAssignees(r.Context(), t).AssigneesAmong(people)
	}
	if t.Type != "" { // uno que la organización no tiene se deja fuera
		typ, err := a.iss.Issues.TypeByName(r.Context(), cp.OrgID, t.Type)
		if err == nil {
			ci.TypeID = &typ.ID
		} else if !errors.Is(err, issues.ErrType) {
			a.failIssue(w, err)
			return false
		}
	}
	return true
}

// templateNames son las plantillas que hay, para quien lee solo el mensaje.
func templateNames(cat issues.Catalog) string { return strings.Join(templateField(cat).Allowed, ", ") }

// fieldProblems dice de cada campo que no vale su id en `fields`, la etiqueta que se ve en la web, lo que pasa y, si se
// elige entre opciones, cuáles son. El id "" es un problema de todo el formulario.
func fieldProblems(t issues.Template, ids []string, errs map[string]string) string {
	msgs := make([]string, 0, len(ids))
	for _, id := range ids {
		msg := errs[id]
		for _, f := range t.Fields {
			if f.ID != id || !f.Answerable() {
				continue
			}
			msg = "`fields." + id + "` («" + f.Label + "»): " + msg
			if len(f.Options) > 0 {
				msg += " Opciones: " + strings.Join(f.Options[:min(len(f.Options), valuesShown)], " | ") + "."
			}
		}
		msgs = append(msgs, msg)
	}
	return strings.Join(msgs, " ")
}

// templateField es `error.details` de `template`: admite las plantillas del proyecto.
func templateField(cat issues.Catalog) campoerr.Dato {
	d := campoerr.Dato{Field: "template", Expected: "el nombre de una plantilla de issue del proyecto"}
	for _, t := range cat.Templates {
		if len(d.Allowed) == valuesShown {
			break
		}
		d.Allowed = append(d.Allowed, t.Slug)
	}
	return d
}

// formField es `error.details` de unas respuestas que el formulario no acepta: el primer campo (ids va ordenado) y los que tiene.
func formField(t issues.Template, ids []string) campoerr.Dato {
	d := campoerr.Dato{Field: "fields"}
	if len(ids) > 0 && ids[0] != "" {
		d.Field = "fields." + ids[0]
	}
	for _, f := range t.Fields {
		if f.Answerable() {
			d.Allowed = append(d.Allowed, f.ID)
		}
	}
	return d
}

// answersField dice cuál de `fields` no se entendió. Un id que el formulario no tiene no se repite: se dan los que sí.
func answersField(t issues.Template, fields map[string]any) campoerr.Dato {
	d := formField(t, nil)
	var odd []string
	for _, id := range d.Allowed {
		if v, sent := fields[id]; sent {
			if _, problem := templateAnswers(t, map[string]any{id: v}); problem != "" {
				odd = append(odd, id)
			}
		}
	}
	if len(odd) == 0 {
		return d
	}
	d.Field, d.Allowed, d.Expected = "fields."+odd[0], nil, "un texto o una lista de textos"
	return d
}

// templateAnswers pasa `fields` a las respuestas del formulario. Un id que el formulario no tiene es un error: quien llama
// lo escribió mal.
func templateAnswers(t issues.Template, fields map[string]any) (issues.Answers, string) {
	known := map[string]bool{}
	for _, f := range t.Fields {
		if f.Answerable() {
			known[f.ID] = true
		}
	}
	out := issues.Answers{}
	for id, v := range fields {
		if !known[id] {
			return nil, fmt.Sprintf("El formulario no tiene el campo «%s».", id)
		}
		switch x := v.(type) {
		case string:
			out[id] = []string{x}
		case []any:
			for _, e := range x {
				s, isText := e.(string)
				if !isText {
					return nil, fmt.Sprintf("«%s» es un texto o una lista de textos.", id)
				}
				out[id] = append(out[id], s)
			}
		default:
			return nil, fmt.Sprintf("«%s» es un texto o una lista de textos.", id)
		}
	}
	return out, ""
}
