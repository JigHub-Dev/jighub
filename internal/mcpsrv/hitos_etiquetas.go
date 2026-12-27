package mcpsrv

// Hitos y etiquetas de un proyecto en MCP. Todo lo decide /api/v1: permisos (project.land para los hitos, project.settings
// para las etiquetas), auditoría y topes.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type milestonesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type milestoneGetInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Milestone string `json:"milestone" jsonschema:"el título del hito o su id"`
	State     string `json:"state,omitempty" jsonschema:"qué issues: open (por omisión) o closed"`
	Page      int    `json:"page,omitempty" jsonschema:"de 30 en 30, desde 1"`
	textFromInput
	textInput
}

type milestoneSaveInput struct {
	Project     string  `json:"project" jsonschema:"org/proyecto"`
	Milestone   string  `json:"milestone,omitempty" jsonschema:"título o id del hito que cambias; sin él se crea uno"`
	Title       *string `json:"title,omitempty" jsonschema:"título (obligatorio al crear)"`
	Description *string `json:"description,omitempty" jsonschema:"descripción en markdown"`
	DueOn       *string `json:"due_on,omitempty" jsonschema:"fecha AAAA-MM-DD; vacía la quita"`
	State       string  `json:"state,omitempty" jsonschema:"closed lo cierra y open lo reabre"`
	MoveOpenTo  string  `json:"move_open_to,omitempty" jsonschema:"solo con state closed: id o título del hito abierto al que pasan las issues abiertas, o none para dejarlas sin hito"`
	Mark        string  `json:"text_version,omitempty" jsonschema:"al cambiar title o description, la marca que dio get_milestone: si ya son otros, no se escribe"`
	idemInput
}

type milestoneOrderInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Milestone string `json:"milestone" jsonschema:"el título del hito o su id"`
	Number    int    `json:"number" jsonschema:"el issue abierto del hito que mueves"`
	Move      string `json:"move" jsonschema:"up, down, first o last"`
}

type labelSaveInput struct {
	Project     string  `json:"project" jsonschema:"org/proyecto"`
	Label       string  `json:"label,omitempty" jsonschema:"nombre de la etiqueta que cambias; sin él se crea una"`
	Name        *string `json:"name,omitempty" jsonschema:"nombre (obligatorio al crear)"`
	Color       *string `json:"color,omitempty" jsonschema:"seis cifras hexadecimales (obligatorio al crear)"`
	Description *string `json:"description,omitempty"`
	idemInput
}

type milestoneDeleteInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Milestone string `json:"milestone" jsonschema:"el título del hito o su id"`
}

type labelDeleteInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Label   string `json:"label" jsonschema:"nombre de la etiqueta del proyecto"`
}

type labelMergeInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Label       string `json:"label" jsonschema:"la etiqueta que se fusiona y desaparece"`
	Into        string `json:"into" jsonschema:"la etiqueta que se queda"`
	ConfirmUses int    `json:"confirm_uses" jsonschema:"los usos de label, como los da list_labels; si no cuadran no cambia nada"`
}

type labelDefaultsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

type milestoneSheet struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"` // solo al crear
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Mark        string  `json:"text_version"`
	DueOn       *string `json:"due_on"`
	State       string  `json:"state"`
	Open        int     `json:"open_issues"`
	Closed      int     `json:"closed_issues"`
	// Solo si el proyecto estima.
	EstimateTotal   *int `json:"estimate_total"`
	EstimateDone    *int `json:"estimate_done"`
	UnestimatedOpen *int `json:"unestimated_open"`
}

type labelSheet struct {
	Name        string `json:"name"`
	URL         string `json:"url"` // solo al crear
	Color       string `json:"color"`
	Description string `json:"description"`
	Inherited   bool   `json:"inherited"`
	Uses        int    `json:"uses"`
	// Solo al renombrar a un grupo exclusivo (save_label).
	GroupDoubled      int    `json:"group_doubled"`
	GroupQuery        string `json:"group_query"`
	GroupQueryPartial bool   `json:"group_query_partial"`
}

func registerMilestonesLabels(srv *mcp.Server, s *session) {
	add(srv, "list_milestones", "Hitos", "Los hitos de un proyecto con su fecha, estado y avance.", true, s.listMilestones)
	add(srv, "get_milestone", "Un hito", "Un hito con su descripción, sus issues (las abiertas, en el orden puesto a mano) y sus propuestas.", true, s.getMilestone)
	addCreate(srv, "save_milestone", "Crear o cambiar un hito", "Sin milestone crea un hito; con él cambia solo lo que mandes, y state lo cierra o lo reabre. Pide project.land.", s.saveMilestone)
	add(srv, "order_milestone", "Ordenar un hito", "Mueve un issue abierto dentro del orden de su hito. Pide project.land.", false, s.orderMilestone)
	add(srv, "list_labels", "Etiquetas", "Las etiquetas de un proyecto, también las heredadas de la organización, con su color y sus usos.", true, s.listLabels)
	addCreate(srv, "save_label", "Crear o cambiar una etiqueta", "Crea una etiqueta del proyecto o, con label, la cambia. En «grupo::valor» el grupo es exclusivo. Las de la organización no se cambian aquí. Pide project.land; renombrar o tapar una de la organización, project.settings.", s.saveLabel)
	add(srv, "add_org_labels", "Añadir las etiquetas de la organización", "Crea en el proyecto las del juego de la organización que le falten; no cambia ni borra ninguna. Pide project.settings.", false, s.addOrgLabels)
	add(srv, "delete_milestone", "Borrar un hito", "Borra un hito: sus issues quedan sin hito. Lo que borra un agente queda en la papelera del proyecto (project_trash). Pide project.land.", false, s.deleteMilestone)
	add(srv, "delete_label", "Borrar una etiqueta", "Borra una etiqueta del proyecto y la quita de donde esté (lo de un agente va a project_trash). Pide project.land.", false, s.deleteLabel)
	add(srv, "project_trash", "Papelera de un proyecto", "Lo que los agentes quitaron (etiquetas, hitos, reglas…): lista o restore. Eliminarlo para siempre lo hace una persona.", false, s.projectTrash)                                                 // papelera.go
	add(srv, "org_trash", "Papelera de una organización", "Tipos de issue y propiedades de proyecto que quitaron los agentes: lo lista o, con action restore, lo devuelve donde estaba. Eliminarlo para siempre lo hace una persona.", false, s.orgTrash) // papelera.go
	add(srv, "merge_label", "Fusionar etiquetas", "Todo lo que lleva label pasa a into y label se borra; no se deshace y solo lo hace una persona. confirm_uses son los usos que da list_labels. Pide project.settings.", false, s.mergeLabel)
}

func (s *session) deleteMilestone(ctx context.Context, in milestoneDeleteInput) (string, error) {
	path, err := s.milestonePath(ctx, in.Project, in.Milestone)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Borrado el hito de ") + in.Project + "." + s.dice(trashedByAgent), nil
}

// s.dice(trashedByAgent) dice dónde queda lo que borra un agente; lo que borra una persona no pasa por la papelera.
const trashedByAgent = " Si la cuenta es de un agente, se devuelve con project_trash."

// labelRoute es la ruta de la etiqueta del proyecto que se nombra.
func labelRoute(project, label string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return labelPath(base, label)
}

func (s *session) deleteLabel(ctx context.Context, in labelDeleteInput) (string, error) {
	path, err := labelRoute(in.Project, in.Label)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Borrada la etiqueta de ") + in.Project + "." + s.dice(trashedByAgent), nil
}

func (s *session) mergeLabel(ctx context.Context, in labelMergeInput) (string, error) {
	path, err := labelRoute(in.Project, in.Label)
	if err != nil {
		return "", err
	}
	var out struct {
		Uses         int    `json:"uses"`
		GroupDoubled int    `json:"group_doubled"`
		GroupQuery   string `json:"group_query"`
	}
	if err := s.post(ctx, path+"/merge", map[string]any{"into": in.Into, "confirm_uses": in.ConfirmUses}, &out); err != nil {
		return "", err
	}
	msg := "Fusionada: " + strconv.Itoa(out.Uses) + " usos pasaron a la de destino."
	if out.GroupDoubled > 0 {
		msg += " " + doubledNote(in.Project, out.GroupDoubled, out.GroupQuery, false)
	}
	return msg, nil
}

// doubledNote dice cuántos issues quedaron con dos etiquetas de un grupo y con qué consulta de list_issues verlos.
func doubledNote(project string, n int, query string, partial bool) string {
	s := "Issues con dos etiquetas del mismo grupo: " + strconv.Itoa(n) + " (no se les quitó ninguna). Para verlos, list_issues en " +
		project + " con query " + strconv.Quote(query) + "."
	if partial {
		s += " La consulta lista los de los valores más usados."
	}
	return s
}

// maxPages es cuántas páginas de 100 se siguen dentro de una llamada de herramienta.
const maxPages = 50

// eachPage da a visit las páginas de una lista de la API hasta que diga que basta. more: se llegó a maxPages y quedaba lista.
func eachPage[T any](ctx context.Context, s *session, path string, visit func([]T) (enough bool)) (more bool, err error) {
	for n, cursor := 0, ""; n < maxPages; n++ {
		var p page[T]
		if err := s.get(ctx, withCursor(path+"?limit=100", cursor), &p); err != nil {
			return false, err
		}
		if visit(p.Data) || p.Next == "" || len(p.Data) == 0 {
			return false, nil
		}
		cursor = p.Next
	}
	return true, nil
}

// allPages junta las páginas de una lista de la API, hasta el tope de eachPage.
func allPages[T any](ctx context.Context, s *session, path string) (out []T, more bool, err error) {
	more, err = eachPage(ctx, s, path, func(data []T) bool {
		out = append(out, data...)
		return false
	})
	if err != nil {
		return nil, false, err
	}
	return out, more, nil
}

// milestonePath es la ruta del hito que se nombra por su id o por su título.
func (s *session) milestonePath(ctx context.Context, project, milestone string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	milestone = strings.TrimSpace(milestone)
	if milestone == "" {
		return "", errors.New("falta «milestone»: el título del hito o su id")
	}
	if id, err := uuid.Parse(milestone); err == nil {
		return base + "/milestones/" + id.String(), nil
	}
	// Los títulos no se repiten en un proyecto: en cuanto aparece, no se piden más páginas.
	found := ""
	more, err := eachPage(ctx, s, base+"/milestones", func(ms []milestoneSheet) bool {
		for _, m := range ms {
			if strings.EqualFold(m.Title, milestone) {
				found = m.ID
				return true
			}
		}
		return false
	})
	switch {
	case err != nil:
		return "", err
	case found != "":
		return base + "/milestones/" + url.PathEscape(found), nil
	case more:
		return "", errors.New("ese título no está entre los primeros hitos del proyecto: nómbralo por su id")
	}
	return "", errors.New("no hay un hito con ese título: míralos con list_milestones")
}

func (t *text) milestone(m milestoneSheet) {
	state := "abierto"
	if m.State == "closed" {
		state = "cerrado"
	}
	due := ""
	if m.DueOn != nil {
		due = ", para el " + *m.DueOn
	}
	points := ""
	if m.EstimateTotal != nil && m.EstimateDone != nil && *m.EstimateTotal > 0 {
		points = ", " + strconv.Itoa(*m.EstimateDone) + " de " + strconv.Itoa(*m.EstimateTotal) + " puntos"
	}
	t.line("- %s [%s%s] %d abiertas, %d cerradas%s (id %s)", t.inline(m.Title, 100), state, due, m.Open, m.Closed, points, m.ID)
}

func (s *session) listMilestones(ctx context.Context, in milestonesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	ms, more, err := allPages[milestoneSheet](ctx, s, base+"/milestones")
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(ms) == 0 {
		t.line("No hay hitos.")
		return t.finish(), nil
	}
	t.open()
	for _, m := range ms {
		t.milestone(m)
	}
	t.close()
	if more {
		t.line("Hay más de %d hitos: aquí van los primeros.", len(ms))
	}
	return t.finish(), nil
}

func (s *session) getMilestone(ctx context.Context, in milestoneGetInput) (string, error) {
	path, err := s.milestonePath(ctx, in.Project, in.Milestone)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Page > 0 {
		q.Set("page", strconv.Itoa(in.Page))
	}
	var d struct {
		Milestone milestoneSheet `json:"milestone"`
		State     string         `json:"state"`
		Page      int            `json:"page"`
		Pages     int            `json:"pages"`
		Issues    []issue        `json:"issues"`
		Proposals struct {
			Open   int `json:"open"`
			Merged int `json:"merged"`
			Closed int `json:"closed"`
			Items  []struct {
				Number int    `json:"number"`
				Title  string `json:"title"`
				State  string `json:"state"`
			} `json:"items"`
		} `json:"proposals"`
	}
	if err := s.get(ctx, path+"?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		return t.restOf(in.TextFrom, false, map[string]string{"description": d.Milestone.Description})
	}
	t.open()
	t.milestone(d.Milestone)
	t.longMarkdown(d.Milestone.Description, 0, 4000, "description")
	if d.Milestone.Mark != "" {
		t.line("text_version: %s", t.inline(d.Milestone.Mark, 40))
	}
	shown := "abiertas"
	if d.State == "closed" {
		shown = "cerradas"
	}
	t.line("Issues %s, página %d de %d:", shown, d.Page, d.Pages)
	for _, i := range d.Issues {
		t.line("#%d %s", i.Number, t.inline(i.Title, 120))
	}
	if n := d.Proposals; n.Open+n.Merged+n.Closed > 0 {
		t.line("Propuestas (no cuentan en el avance): %d abiertas, %d unidas, %d cerradas sin unir.", n.Open, n.Merged, n.Closed)
		states := map[string]string{"open": "abierta", "merged": "unida", "closed": "cerrada"}
		for _, x := range n.Items {
			t.line("Propuesta #%d (%s) %s", x.Number, states[x.State], t.inline(x.Title, 120))
		}
		if rest := n.Open + n.Merged + n.Closed - len(n.Items); rest > 0 {
			t.line("Y %d más.", rest)
		}
	}
	t.close()
	return t.finish(), nil
}

func (s *session) saveMilestone(ctx context.Context, in milestoneSaveInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	for k, v := range map[string]*string{"title": in.Title, "description": in.Description, "due_on": in.DueOn} {
		if v != nil {
			body[k] = *v
		}
	}
	method, path, said := http.MethodPost, base+"/milestones", "Creado el hito:"
	if strings.TrimSpace(in.Milestone) == "" {
		if in.State != "" {
			return "", errors.New("un hito nace abierto: state va con milestone")
		}
	} else {
		if in.State != "" {
			body["state"] = in.State
		}
		if in.MoveOpenTo != "" {
			body["move_open_to"] = in.MoveOpenTo
		}
		if len(body) == 0 {
			return "", errors.New("di qué cambias: title, description, due_on o state")
		}
		if in.Mark != "" {
			body["text_version"] = in.Mark
		}
		if path, err = s.milestonePath(ctx, in.Project, in.Milestone); err != nil {
			return "", err
		}
		method, said = http.MethodPatch, "Guardado el hito:"
	}
	var m milestoneSheet
	if err := s.call(ctx, method, path, body, &m); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s", said)
	t.open()
	t.milestone(m)
	t.close()
	if m.URL != "" {
		t.line("%s", t.inline(m.URL, 300))
		t.line("Para meter issues en él: open_issue o update_issue con milestone (su título).")
	}
	if method == http.MethodPost {
		t.line("Para deshacerlo: delete_milestone con su título (lo que borra un agente queda en project_trash).")
	}
	return t.finish(), nil
}

func (s *session) orderMilestone(ctx context.Context, in milestoneOrderInput) (string, error) {
	if in.Number <= 0 {
		return "", errors.New("falta «number»: el issue que mueves")
	}
	path, err := s.milestonePath(ctx, in.Project, in.Milestone)
	if err != nil {
		return "", err
	}
	var out struct {
		Position int `json:"position"`
	}
	if err := s.call(ctx, http.MethodPut, path+"/issues/"+strconv.Itoa(in.Number)+"/position", map[string]string{"move": in.Move}, &out); err != nil {
		return "", err
	}
	return "#" + strconv.Itoa(in.Number) + " quedó en el puesto " + strconv.Itoa(out.Position) + " de su hito.", nil
}

func (t *text) label(l labelSheet) {
	inherited := ""
	if l.Inherited {
		inherited = ", de la organización"
	}
	t.line("- %s (#%s, %d usos%s) %s", t.inline(l.Name, 50), t.inline(l.Color, 6), l.Uses, inherited, t.inline(l.Description, 200))
}

func (s *session) listLabels(ctx context.Context, in milestonesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	list, more, err := allPages[labelSheet](ctx, s, base+"/labels")
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list) == 0 {
		t.line("No hay etiquetas.")
		return t.finish(), nil
	}
	t.open()
	for _, l := range list {
		t.label(l)
	}
	t.close()
	if more {
		t.line("Hay más de %d etiquetas: aquí van las primeras.", len(list))
	}
	return t.finish(), nil
}

// labelPath es la ruta de una etiqueta por su nombre.
func labelPath(base, name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" || name == "." || name == ".." {
		return "", errors.New("falta «label»: el nombre de la etiqueta")
	}
	return base + "/labels/" + url.PathEscape(name), nil
}

func (s *session) saveLabel(ctx context.Context, in labelSaveInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	for k, v := range map[string]*string{"name": in.Name, "color": in.Color, "description": in.Description} {
		if v != nil {
			body[k] = *v
		}
	}
	method, path, said := http.MethodPost, base+"/labels", "Creada la etiqueta:"
	if strings.TrimSpace(in.Label) != "" {
		if len(body) == 0 {
			return "", errors.New("di qué cambias: name, color o description")
		}
		if path, err = labelPath(base, in.Label); err != nil {
			return "", err
		}
		method, said = http.MethodPatch, "Guardada la etiqueta:"
	}
	var l labelSheet
	if err := s.call(ctx, method, path, body, &l); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s", said)
	t.open()
	t.label(l)
	if l.GroupDoubled > 0 {
		t.line("%s", doubledNote(in.Project, l.GroupDoubled, l.GroupQuery, l.GroupQueryPartial))
	}
	t.close()
	if l.URL != "" {
		t.line("%s", t.inline(l.URL, 300))
		t.line("Para ponerla: open_issue o update_issue con labels (su nombre).")
	}
	if method == http.MethodPost {
		t.line("Para deshacerlo: delete_label con su nombre (lo que borra un agente queda en project_trash).")
	}
	return t.finish(), nil
}

func (s *session) addOrgLabels(ctx context.Context, in labelDefaultsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Added []string `json:"added"`
	}
	if err := s.post(ctx, base+"/labels/defaults", nil, &out); err != nil {
		return "", err
	}
	if len(out.Added) == 0 {
		return s.dice("No faltaba ninguna."), nil
	}
	t := newText(ctx, textInput{})
	t.open()
	for _, n := range out.Added {
		t.line(s.dice("Añadida: %s"), t.inline(n, 50))
	}
	t.close()
	return t.finish(), nil
}
