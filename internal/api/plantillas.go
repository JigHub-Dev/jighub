package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Plantillas de issue: listarlas y abrir con una, con la misma validación que la web. Un proyecto que cerró el issue en
// blanco solo admite abrir así.

type issueTemplateJSON struct {
	Template    string                   `json:"template"` // lo que va en `template` al abrir
	Name        string                   `json:"name"`
	About       string                   `json:"about"`
	TitlePrefix string                   `json:"title_prefix"`
	Kind        string                   `json:"kind"`
	Type        string                   `json:"type,omitempty"` // tipo de issue que fija
	Labels      []string                 `json:"labels"`
	Assignees   []string                 `json:"assignees"`
	Body        string                   `json:"body"` // texto inicial de `body`; vacío con formulario
	Fields      []issueTemplateFieldJSON `json:"fields"`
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
}

type issueCatalogJSON struct {
	BlankEnabled bool                `json:"blank_enabled"` // false: abrir pide `template`
	Templates    []issueTemplateJSON `json:"templates"`
}

// issueNewIn es el cuerpo para abrir un issue. Con formulario, `fields` va por id de campo (un texto, o una lista en
// dropdown múltiple y checkboxes) y `body` no se manda.
type issueNewIn struct {
	Title     *string        `json:"title"`
	Body      *string        `json:"body,omitempty"`
	Kind      *string        `json:"kind,omitempty"`
	Labels    *[]string      `json:"labels,omitempty"`
	Assignees *[]string      `json:"assignees,omitempty"`
	Milestone *string        `json:"milestone,omitempty"` // título
	Type      *string        `json:"type,omitempty"`      // tipo de issue por nombre (con `project.land`)
	Template  *string        `json:"template,omitempty"`
	Fields    map[string]any `json:"fields,omitempty"`
}

// catalog es lo que el proyecto ofrece. Sin jigd, o si no contesta, las de fábrica (como la web). Lo que devuelve lo comparten
// todas las peticiones (issues.LoadCatalog): no se modifica.
func (a *API) catalog(ctx context.Context, p store.Project) issues.Catalog {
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
	cat := a.catalog(r.Context(), p)
	out := issueCatalogJSON{BlankEnabled: cat.BlankEnabled, Templates: []issueTemplateJSON{}}
	for _, t := range cat.Templates {
		j := issueTemplateJSON{Template: t.Slug, Name: t.Name, About: t.About, TitlePrefix: t.Title, Kind: t.Kind, Type: t.Type,
			Labels: append([]string{}, t.Labels...), Assignees: append([]string{}, t.Assignees...), Body: t.Body, Fields: []issueTemplateFieldJSON{}}
		for _, f := range t.Fields {
			if f.Answerable() {
				j.Fields = append(j.Fields, issueTemplateFieldJSON{ID: f.ID, Type: f.Type, Label: f.Label, Description: f.Description,
					Required: f.Required, Options: append([]string{}, f.Options...), Multiple: f.Multiple,
					RequiredOptions: append([]string{}, f.RequiredOptions...), Value: f.Value})
			}
		}
		out.Templates = append(out.Templates, j)
	}
	ok(w, out)
}

// useTemplate aplica la plantilla pedida al issue que se va a crear: descripción compuesta, tipo, etiquetas y responsables.
// Responde el error y devuelve false si no se puede abrir así. `web` es la dirección del formulario en la web.
func (a *API) useTemplate(w http.ResponseWriter, r *http.Request, p store.Project, cp conv.Project, in issueNewIn, ci *issues.CreateInput, web string) bool {
	slug := ""
	if in.Template != nil {
		slug = strings.TrimSpace(*in.Template)
	}
	cat := a.catalog(r.Context(), p)
	if slug == "" {
		if !cat.BlankEnabled {
			fail(w, http.StatusUnprocessableEntity, "template_required", "Este proyecto exige una plantilla para abrir issues: elige una de `issue-templates` y mándala en `template`, o ábrelo en la web: "+web)
			return false
		}
		if len(in.Fields) > 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`fields` pide `template`.")
			return false
		}
		return true
	}
	t, found := issues.FindTemplate(cat.Templates, slug)
	if !found {
		fail(w, http.StatusUnprocessableEntity, "unknown_template", "El proyecto no tiene la plantilla «"+slug+"»: mira `issue-templates`.")
		return false
	}
	if !t.Form {
		if len(in.Fields) > 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Esta plantilla no tiene formulario: el texto va en `body`.")
			return false
		}
	} else {
		if in.Body != nil && *in.Body != "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Esta plantilla tiene formulario: la descripción sale de `fields`, sin `body`.")
			return false
		}
		answers, problem := templateAnswers(t, in.Fields)
		if problem != "" {
			fail(w, http.StatusUnprocessableEntity, "invalid_fields", problem)
			return false
		}
		body, errs := t.Compose(answers)
		if len(errs) > 0 {
			ids := make([]string, 0, len(errs))
			for id := range errs {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			msgs := make([]string, 0, len(ids))
			for _, id := range ids {
				msgs = append(msgs, strings.TrimPrefix(id+": "+errs[id], ": "))
			}
			fail(w, http.StatusUnprocessableEntity, "invalid_fields", strings.Join(msgs, " "))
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
