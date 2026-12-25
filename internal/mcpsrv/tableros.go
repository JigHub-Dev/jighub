package mcpsrv

// Tableros de planificación por MCP. Todo lo decide /api/v1: los permisos, lo que solo hace una persona (publicar un tablero,
// borrar lo que se pierde para siempre) y la auditoría.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type boardOrgInput struct {
	Org string `json:"org" jsonschema:"organización"`
	cursorInput
	textInput
}

type boardRef struct {
	Org   string `json:"org" jsonschema:"organización"`
	Board int    `json:"board" jsonschema:"número del tablero (list_boards)"`
}

type boardGetInput struct {
	boardRef
	textFromInput
	textInput
}

type boardItemsInput struct {
	boardRef
	Query    string `json:"query,omitempty" jsonschema:"filtro: la búsqueda de issues más campo:valor, no:campo, proyecto: e is:borrador"`
	Sort     string `json:"sort,omitempty" jsonschema:"una de ref, title, state, assignees, labels, milestone, project, type (el tipo), kind (la clase), column o el nombre o id de un campo propio; sin él, el orden manual"`
	Desc     bool   `json:"desc,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
	Archived bool   `json:"archived,omitempty" jsonschema:"true: los archivados (pide poder cambiar el tablero)"`
	textInput
}

type boardCreateInput struct {
	Org         string `json:"org" jsonschema:"organización"`
	Title       string `json:"title,omitempty" jsonschema:"título (al copiar, opcional)"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty" jsonschema:"private, internal (por defecto) o public (dueño de la organización y project.visibility)"`
	CopyFrom    int    `json:"copy_from,omitempty" jsonschema:"número del tablero que se copia"`
	Drafts      bool   `json:"drafts,omitempty" jsonschema:"al copiar: también los borradores"`
	Issues      bool   `json:"issues,omitempty" jsonschema:"al copiar: también los issues"`
	idemInput
}

type boardUpdateInput struct {
	boardRef
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Visibility  string  `json:"visibility,omitempty" jsonschema:"private o internal"`
	Closed      *bool   `json:"closed,omitempty" jsonschema:"true cierra el tablero; false lo reabre"`
	// ArchiveAfterDays: 0 lo apaga.
	ArchiveAfterDays *int   `json:"archive_after_days,omitempty" jsonschema:"archivar solo lo cerrado hace más de estos días (1 a 365; 0 no)"`
	Mark             string `json:"text_version,omitempty" jsonschema:"al cambiar title o description, la marca que dio get_board: si ya son otros, no se escribe"`
}

type boardAddInput struct {
	idemInput
	boardRef
	Issue string `json:"issue,omitempty" jsonschema:"proyecto#12"`
	// Por búsqueda: project y query, en lugar de issue o title.
	Project string `json:"project,omitempty" jsonschema:"con query: el proyecto (su nombre corto) cuyos issues se añaden"`
	Query   string `json:"query,omitempty" jsonschema:"añade todos los issues de project que la cumplan, como is:open etiqueta:bug (hasta 200)"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"con query: solo decir cuáles entrarían, sin añadir ninguno"`
	Title   string `json:"title,omitempty" jsonschema:"sin issue: título de un borrador"`
	Body    string `json:"body,omitempty" jsonschema:"texto del borrador"`
	// Values pone la columna y los campos al añadir; no va con query.
	Values map[string]string `json:"values,omitempty" jsonschema:"campos al añadirlo, como {«Estado»: «En curso»}; no va con query"`
}

type boardItemChangeInput struct {
	boardRef
	Item      string  `json:"item" jsonschema:"proyecto#12 si es un issue, o el id del ítem (board_items)"`
	Field     string  `json:"field,omitempty" jsonschema:"campo cuyo valor se pone"`
	Value     string  `json:"value,omitempty" jsonschema:"valor de field; vacío lo quita"`
	Before    string  `json:"before,omitempty" jsonschema:"colocarlo justo antes de este ítem (proyecto#12 o id)"`
	After     string  `json:"after,omitempty" jsonschema:"colocarlo justo después de este ítem (proyecto#12 o id)"`
	Title     *string `json:"title,omitempty" jsonschema:"título nuevo (solo borradores)"`
	Body      *string `json:"body,omitempty" jsonschema:"texto nuevo (solo borradores)"`
	ConvertTo string  `json:"convert_to,omitempty" jsonschema:"proyecto donde el borrador se convierte en issue"`
	Archived  *bool   `json:"archived,omitempty" jsonschema:"true archiva el issue en el tablero; false lo devuelve"`
	Remove    bool    `json:"remove,omitempty" jsonschema:"quita el ítem del tablero (el issue sigue; un borrador se pierde)"`
}

type boardBulkInput struct {
	boardRef
	Items  []string `json:"items" jsonschema:"proyecto#12 o ids de ítems, hasta 200"`
	Action string   `json:"action" jsonschema:"field, close, close_not_planned, reopen, status, label, unlabel, assign, unassign, milestone o no_milestone"`
	Field  string   `json:"field,omitempty"`
	Value  string   `json:"value,omitempty"`
	DryRun bool     `json:"dry_run,omitempty" jsonschema:"solo decir qué cambiaría y qué fallaría, sin escribir"`
}

type boardFieldEditInput struct {
	boardRef
	Action      string         `json:"action" jsonschema:"create, rename, delete, limits, add_option, edit_option, delete_option, add_iterations, edit_iteration, delete_iteration o roll_iteration"`
	Field       string         `json:"field,omitempty" jsonschema:"campo (id o nombre); no con create"`
	Name        string         `json:"name,omitempty" jsonschema:"nombre del campo (create, rename) o de la opción"`
	Kind        string         `json:"kind,omitempty" jsonschema:"create: text, number, date, select o iteration"`
	Options     []string       `json:"options,omitempty" jsonschema:"create de un select"`
	Option      string         `json:"option,omitempty" jsonschema:"opción (id o nombre) que se cambia o borra"`
	Color       string         `json:"color,omitempty" jsonschema:"seis cifras hexadecimales"`
	Description *string        `json:"description,omitempty" jsonschema:"descripción de la opción"`
	ClosesIssue *bool          `json:"closes_issue,omitempty" jsonschema:"edit_option: true si llegar a esta columna cierra el issue"`
	Iteration   string         `json:"iteration,omitempty" jsonschema:"iteración (id o título)"`
	To          string         `json:"to,omitempty" jsonschema:"roll_iteration: iteración de destino (id o título); sin ella, la siguiente"`
	Title       string         `json:"title,omitempty" jsonschema:"título de la iteración"`
	StartsOn    string         `json:"starts_on,omitempty" jsonschema:"AAAA-MM-DD"`
	Days        int            `json:"days,omitempty"`
	Count       int            `json:"count,omitempty" jsonschema:"cuántas iteraciones"`
	Limits      map[string]int `json:"limits,omitempty" jsonschema:"columna (opción o iteración) y su límite; 0 lo quita"`

	ConfirmValues *int `json:"confirm_values,omitempty" jsonschema:"delete, delete_option y delete_iteration: cuántos valores de ítems se pierden (lo dice el primer intento)"`
}

type boardViewEditInput struct {
	boardRef
	Action  string    `json:"action" jsonschema:"create, update, delete o default (en cuál se te abre)"`
	Mine    bool      `json:"mine,omitempty" jsonschema:"true: vista propia, solo la ve quien la guarda"`
	View    string    `json:"view,omitempty" jsonschema:"id de la vista; con default, vacío quita la elegida"`
	Name    *string   `json:"name,omitempty"`
	Layout  string    `json:"layout,omitempty" jsonschema:"create: table, board o roadmap"`
	Filter  *string   `json:"filter,omitempty"`
	Sort    *string   `json:"sort,omitempty" jsonschema:"ordenar por: ref, title, state, assignees, labels, milestone, project, type (el tipo), kind (la clase), column o el nombre o id de un campo propio; vacío, el orden manual"`
	Desc    *bool     `json:"desc,omitempty"`
	Group   *string   `json:"group,omitempty" jsonschema:"table: agrupar por: state, assignees, labels, milestone, project, type (el tipo), kind (la clase), column o el nombre o id de un campo propio; vacío, sin agrupar"`
	Columns *[]string `json:"columns,omitempty"`
	Field   *string   `json:"field,omitempty"`
	Dates   *string   `json:"dates,omitempty"`
	Start   *string   `json:"start,omitempty"`
	Scale   *string   `json:"scale,omitempty" jsonschema:"weeks o months"`
}

type boardRuleInput struct {
	boardRef
	Trigger string `json:"trigger" jsonschema:"added, assigned, proposed (una propuesta lo cerraría), closed o reopened"`
	Field   string `json:"field,omitempty" jsonschema:"campo de selección"`
	Option  string `json:"option,omitempty" jsonschema:"opción que se pone; sin field ni option se quita la regla"`
}

type boardInfo struct {
	ArchiveAfterDays int    `json:"archive_after_days"`
	Number           int    `json:"number"`
	Title            string `json:"title"`
	Description      string `json:"description"`
	Mark             string `json:"text_version"`
	Visibility       string `json:"visibility"`
	Closed           bool   `json:"closed"`
	Items            int    `json:"items"`
	URL              string `json:"url"`
	Fields           []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Options []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Limit int    `json:"limit"`
		} `json:"options"`
		Iterations []struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			StartsOn string `json:"starts_on"`
			EndsOn   string `json:"ends_on"`
			Limit    int    `json:"limit"`
		} `json:"iterations"`
	} `json:"fields"`
	Views []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Layout string `json:"layout"`
		Filter string `json:"filter"`
		Mine   bool   `json:"mine"`
	} `json:"views"`
	Rules []struct {
		Trigger string `json:"trigger"`
		Field   string `json:"field"`
		Option  string `json:"option"`
	} `json:"rules"`
	Total  int `json:"total_items"`
	Closd  int `json:"closed_items"`
	Hidden int `json:"hidden_items"`
}

type boardEntry struct {
	ID    string `json:"id"`
	URL   string `json:"url"` // solo al añadirlo
	Type  string `json:"type"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Issue *struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		State   string `json:"state"`
	} `json:"issue"`
	Values map[string]struct {
		Value any `json:"value"`
	} `json:"values"`
}

func registerBoards(srv *mcp.Server, s *session) {
	add(srv, "list_boards", "Listar tableros", "Los tableros de planificación de una organización que puedes leer.", true, s.listBoards)
	add(srv, "get_board", "Leer un tablero", "Un tablero con sus campos, opciones, iteraciones, límites, vistas y reglas.", true, s.getBoard)
	add(srv, "board_items", "Ítems de un tablero", "Los ítems de un tablero (issues y borradores) con sus valores; filtra con query. Solo salen los de proyectos que puedes leer.", true, s.boardItems)
	addCreate(srv, "create_board", "Crear o copiar un tablero", "Crea un tablero, o copia uno con copy_from. Pide org.project.create. Hacerlo público pide además project.visibility y ser dueño de la organización.", s.createBoard)
	add(srv, "update_board", "Cambiar un tablero", "Edita, cierra o reabre un tablero y archiva lo cerrado hace N días. Pide org.project.create; public, además project.visibility y ser dueño.", false, s.updateBoard)
	addCreate(srv, "add_board_item", "Añadir al tablero", "Añade a un tablero un issue (proyecto#12), un borrador o, con project y query, los issues que la cumplan. Pide org.project.create.", s.addBoardItem)
	add(srv, "change_board_item", "Cambiar un ítem", "Pone un valor, mueve, edita o convierte un borrador en issue, archiva o quita un ítem; lo que quitas se restaura con board_trash.", false, s.changeBoardItem)
	add(srv, "bulk_board_items", "Cambiar varios ítems", "Un mismo cambio en hasta 200 ítems. Lo que toca el issue pide además project.land. Antes de un cambio grande, llámala con dry_run.", false, s.bulkBoardItems)
	add(srv, "edit_board_field", "Campos de un tablero", "Campos, opciones, iteraciones y límites de un tablero. Si algo tiene valores no lo borra a la primera: repite con confirm_values; queda en board_trash.", false, s.editBoardField)
	add(srv, "edit_board_view", "Vistas de un tablero", "Crea, cambia y borra vistas del tablero o propias, y elige en cuál se abre.", false, s.editBoardView)
	add(srv, "board_trash", "Papelera de un tablero", "Lo que los agentes quitaron de un tablero: lista o restore. Eliminarlo para siempre lo hace una persona.", false, s.boardTrash) // papelera.go
	add(srv, "set_board_rule", "Reglas de un tablero", "Qué opción se pone al añadir, cerrar, reabrir o asignar un issue; sin field ni option quita la regla.", false, s.setBoardRule)
}

// boardSeg es un trozo de ruta que escribió quien llama.
func boardSeg(s, que string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "", errors.New("falta «" + que + "»")
	}
	return url.PathEscape(s), nil
}

func boardsPath(org string) (string, error) {
	o, err := boardSeg(org, "org")
	if err != nil || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre de la organización")
	}
	return "/api/v1/orgs/" + o + "/boards", nil
}

func (r boardRef) path() (string, error) {
	base, err := boardsPath(r.Org)
	if err != nil {
		return "", err
	}
	if r.Board < 1 {
		return "", errors.New("«board» es el número del tablero")
	}
	return base + "/" + strconv.Itoa(r.Board), nil
}

func (s *session) listBoards(ctx context.Context, in boardOrgInput) (string, error) {
	base, err := boardsPath(in.Org)
	if err != nil {
		return "", err
	}
	var list page[boardInfo]
	if err := s.get(ctx, withCursor(base+"?limit=100", in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "No hay tableros que puedas leer.", nil
	}
	t := newText(ctx, in.textInput)
	t.open()
	for _, b := range list.Data {
		state := enclaro.Visibilidad(b.Visibility)
		if b.Closed {
			state += ", cerrado"
		}
		t.line("%d · %s · %s · %d ítems", b.Number, state, t.inline(b.Title, 120), b.Items)
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) getBoard(ctx context.Context, in boardGetInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	var b boardInfo
	if err := s.get(ctx, path, &b); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		return t.restOf(in.TextFrom, false, map[string]string{"description": b.Description})
	}
	closed := ""
	if b.Closed {
		closed = " · cerrado"
	}
	t.line("Tablero %d de %s · %s%s · %d ítems (%d cerrados, %d que no puedes ver)", b.Number, in.Org, enclaro.Visibilidad(b.Visibility), closed, b.Total, b.Closd, b.Hidden)
	t.open()
	t.line("%s", t.inline(b.Title, 120))
	if b.Description != "" {
		t.longMarkdown(b.Description, 0, 2000, "description")
	}
	if b.Mark != "" {
		t.line("text_version: %s", t.inline(b.Mark, 40))
	}
	if b.ArchiveAfterDays > 0 {
		t.line("Archiva solo lo cerrado hace más de %d días.", b.ArchiveAfterDays)
	}
	names := map[string]string{}
	for _, f := range b.Fields {
		names[f.ID] = f.Name
		t.line("Campo %s (%s) %s", t.inline(f.Name, 60), f.Kind, f.ID)
		for _, o := range f.Options {
			names[o.ID] = o.Name
			t.line("  opción %s %s%s", t.inline(o.Name, 60), o.ID, limitText(o.Limit))
		}
		for _, i := range f.Iterations {
			t.line("  iteración %s %s · %s a %s%s", t.inline(i.Title, 60), i.ID, i.StartsOn, i.EndsOn, limitText(i.Limit))
		}
	}
	for _, v := range b.Views {
		mine := ""
		if v.Mine {
			mine = " · propia"
		}
		t.line("Vista %s (%s) %s%s %s", t.inline(v.Name, 60), v.Layout, v.ID, mine, t.inline(v.Filter, 200))
	}
	for _, r := range b.Rules {
		t.line("Regla %s: %s = %s", r.Trigger, t.inline(names[r.Field], 60), t.inline(names[r.Option], 60))
	}
	t.close()
	t.line("%s", b.URL)
	return t.finish(), nil
}

func limitText(n int) string {
	if n == 0 {
		return ""
	}
	return " · límite " + strconv.Itoa(n)
}

func (s *session) boardItems(ctx context.Context, in boardItemsInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Archived {
		var list struct {
			Data []struct {
				ID      string `json:"id"`
				Project string `json:"project"`
				Number  int    `json:"number"`
				Title   string `json:"title"`
			} `json:"data"`
			Next string `json:"next_cursor"`
		}
		q := url.Values{"limit": {"50"}}
		if in.Cursor != "" {
			q.Set("cursor", in.Cursor)
		}
		if err := s.get(ctx, path+"/archived?"+q.Encode(), &list); err != nil {
			return "", err
		}
		if len(list.Data) == 0 && list.Next == "" {
			return "No hay archivados.", nil
		}
		t.open()
		for _, it := range list.Data {
			t.line("%s · %s#%d · %s", it.ID, it.Project, it.Number, t.inline(it.Title, 160))
		}
		t.close()
		if list.Next != "" {
			t.line("Hay más: cursor %s", list.Next)
		}
		return t.finish(), nil
	}
	q := url.Values{"limit": {"50"}}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Sort != "" {
		q.Set("sort", in.Sort)
	}
	if in.Desc {
		q.Set("order", "desc")
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list struct {
		Data []boardEntry `json:"data"`
		Next string       `json:"next_cursor"`
	}
	if err := s.get(ctx, path+"/items?"+q.Encode(), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "No hay ítems.", nil
	}
	t.open()
	for _, it := range list.Data {
		ref := "borrador"
		if it.Issue != nil {
			ref = fmt.Sprintf("%s#%d (%s)", it.Issue.Project, it.Issue.Number, enClaro(it.Issue.State))
		}
		var vals []string
		for name, v := range it.Values {
			raw, _ := json.Marshal(v.Value)
			vals = append(vals, name+"="+strings.Trim(string(raw), `"`))
		}
		sort.Strings(vals)
		t.line("%s · %s · %s · %s", it.ID, ref, t.inline(it.Title, 160), t.inline(strings.Join(vals, ", "), 300))
		if it.Body != "" {
			t.markdown(it.Body, 300)
		}
	}
	t.close()
	if list.Next != "" {
		t.line("Hay más: cursor %s", list.Next)
	}
	return t.finish(), nil
}

func (s *session) createBoard(ctx context.Context, in boardCreateInput) (string, error) {
	base, err := boardsPath(in.Org)
	if err != nil {
		return "", err
	}
	path, body := base, map[string]any{"title": in.Title, "description": in.Description, "visibility": in.Visibility}
	if in.CopyFrom > 0 {
		path, body = base+"/"+strconv.Itoa(in.CopyFrom)+"/copy", map[string]any{"title": in.Title, "drafts": in.Drafts, "issues": in.Issues}
	}
	var b boardInfo
	if err := s.post(ctx, path, body, &b); err != nil {
		return "", err
	}
	return "Creado el tablero " + strconv.Itoa(b.Number) + " de " + in.Org + ": " + b.URL + undoHint("update_board con org="+in.Org+", board="+strconv.Itoa(b.Number)+" y closed=true lo cierra"), nil
}

func (s *session) updateBoard(ctx context.Context, in boardUpdateInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Title != nil {
		body["title"] = *in.Title
	}
	if in.Description != nil {
		body["description"] = *in.Description
	}
	if in.Visibility != "" {
		body["visibility"] = in.Visibility
	}
	if in.Closed != nil {
		body["closed"] = *in.Closed
	}
	if in.ArchiveAfterDays != nil {
		body["archive_after_days"] = *in.ArchiveAfterDays
	}
	if in.Mark != "" {
		body["text_version"] = in.Mark
	}
	var b boardInfo
	if err := s.call(ctx, http.MethodPatch, path, body, &b); err != nil {
		return "", err
	}
	return "Guardado el tablero " + strconv.Itoa(in.Board) + ".", nil
}

func (s *session) addBoardItem(ctx context.Context, in boardAddInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	if in.DryRun && in.Query == "" {
		return "", errors.New("dry_run va solo con «query»; no se añadió nada")
	}
	if in.Query != "" {
		if len(in.Values) > 0 {
			return "", errors.New("«values» no va con «query»: añade primero y usa bulk_board_items")
		}
		var m struct {
			Added     int   `json:"added"`
			Already   int   `json:"already"`
			Remaining int   `json:"remaining"`
			DryRun    bool  `json:"dry_run"`
			Numbers   []int `json:"numbers"`
		}
		body := map[string]any{"project": in.Project, "query": in.Query}
		if in.DryRun {
			body["dry_run"] = true
		}
		if err := s.post(ctx, path+"/items/matching", body, &m); err != nil {
			return "", err
		}
		if m.DryRun {
			nums := make([]string, len(m.Numbers))
			for i, n := range m.Numbers {
				nums[i] = "#" + strconv.Itoa(n)
			}
			return fmt.Sprintf("Simulacro: no se añadió nada. Entrarían: %d %s. Ya están: %d. Quedarían para otra llamada: %d.", m.Added, strings.Join(nums, " "), m.Already, m.Remaining), nil
		}
		return fmt.Sprintf("Añadidos: %d. Ya estaban: %d. Quedan por añadir (repite la llamada): %d.", m.Added, m.Already, m.Remaining), nil
	}
	body := map[string]any{"issue": in.Issue}
	if in.Issue == "" {
		body = map[string]any{"draft": map[string]any{"title": in.Title, "body": in.Body}}
	}
	if len(in.Values) > 0 {
		body["values"] = in.Values
	}
	var it boardEntry
	if err := s.post(ctx, path+"/items", body, &it); err != nil {
		return "", err
	}
	return "Añadido el ítem " + it.ID + "." + boardNext(it.URL, "Para moverlo o ponerle campos: change_board_item (item="+it.ID+"); con remove=true se quita."), nil
}

// boardNext es el enlace de lo recién creado en un tablero y la herramienta que suele venir después.
func boardNext(url, next string) string {
	if url == "" {
		return "\n" + next
	}
	return "\n" + oneLine(url, 300) + "\n" + next
}

func (s *session) changeBoardItem(ctx context.Context, in boardItemChangeInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	id, err := boardSeg(in.Item, "item")
	if err != nil {
		return "", err
	}
	item := path + "/items/" + id
	var done []string
	step := func(what, method, to string, body any) error {
		if err := s.call(ctx, method, to, body, nil); err != nil {
			if len(done) > 0 {
				return fmt.Errorf("ya quedó: %s. Falló %s: %w", strings.Join(done, ", "), what, err)
			}
			return err
		}
		done = append(done, what)
		return nil
	}
	if in.Remove {
		if err := step("quitado", http.MethodDelete, item, nil); err != nil {
			return "", err
		}
		return "Quitado el ítem.", nil
	}
	if in.Title != nil || in.Body != nil {
		body := map[string]any{}
		if in.Title != nil {
			body["title"] = *in.Title
		}
		if in.Body != nil {
			body["body"] = *in.Body
		}
		if err := step("borrador editado", http.MethodPatch, item, body); err != nil {
			return "", err
		}
	}
	if in.Field != "" {
		f, err := boardSeg(in.Field, "field")
		if err != nil {
			return "", err
		}
		if err := step("valor puesto", http.MethodPut, item+"/values/"+f, map[string]any{"value": in.Value}); err != nil {
			return "", err
		}
	}
	if in.Before != "" || in.After != "" {
		if err := step("movido", http.MethodPut, item+"/position", map[string]any{"before": in.Before, "after": in.After}); err != nil {
			return "", err
		}
	}
	if in.ConvertTo != "" {
		if err := step("convertido en issue", http.MethodPost, item+"/convert", map[string]any{"project": in.ConvertTo}); err != nil {
			return "", err
		}
	}
	if in.Archived != nil {
		method, what := http.MethodPut, "archivado"
		if !*in.Archived {
			method, what = http.MethodDelete, "desarchivado"
		}
		if err := step(what, method, item+"/archived", nil); err != nil {
			return "", err
		}
	}
	if len(done) == 0 {
		return "", errors.New("di qué cambias: field, before, after, title, body, convert_to, archived o remove")
	}
	return "Hecho: " + strings.Join(done, ", ") + ".", nil
}

func (s *session) bulkBoardItems(ctx context.Context, in boardBulkInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	var out struct {
		Changed   int `json:"changed"`
		Unchanged int `json:"unchanged"`
		Failed    []struct {
			Ref   string `json:"ref"`
			Error string `json:"error"`
		} `json:"failed"`
		DryRun bool     `json:"dry_run"`
		Closes []string `json:"closes"`
	}
	body := map[string]any{"items": in.Items, "action": in.Action, "field": in.Field, "value": in.Value}
	if in.DryRun {
		body["dry_run"] = true
	}
	if err := s.post(ctx, path+"/items/bulk", body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if out.DryRun {
		t.line("Simulacro: no se cambió nada. Cambiarían %d, ya están así %d, fallarían %d.", out.Changed, out.Unchanged, len(out.Failed))
		if len(out.Closes) > 0 {
			t.line("Se cerrarían: %s", t.inline(strings.Join(out.Closes, " "), 2000))
		}
	} else {
		t.line("Cambiados %d, ya estaban %d, fallaron %d.", out.Changed, out.Unchanged, len(out.Failed))
	}
	for _, f := range out.Failed {
		t.line("  %s: %s", t.inline(f.Ref, 80), t.inline(f.Error, 200))
	}
	if len(out.Failed) > 0 && out.Changed+out.Unchanged == 0 && !out.DryRun {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}

func (s *session) editBoardField(ctx context.Context, in boardFieldEditInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	method, to, body := http.MethodPost, path+"/fields", map[string]any{}
	if in.Action == "create" {
		body = map[string]any{"name": in.Name, "kind": in.Kind, "options": in.Options, "starts_on": in.StartsOn, "days": in.Days, "count": in.Count}
	} else {
		f, err := boardSeg(in.Field, "field")
		if err != nil {
			return "", err
		}
		to += "/" + f
		sub := func(kind, ref, que string) error {
			x, err := boardSeg(ref, que)
			to += "/" + kind + "/" + x
			return err
		}
		switch in.Action {
		case "rename":
			method, body = http.MethodPatch, map[string]any{"name": in.Name}
		case "delete":
			method, body = http.MethodDelete, nil
		case "limits":
			method, to, body = http.MethodPut, to+"/limits", map[string]any{"limits": in.Limits}
		case "add_option":
			to += "/options"
			body = map[string]any{"name": in.Name, "color": in.Color}
			if in.Description != nil {
				body["description"] = *in.Description
			}
		case "edit_option":
			method = http.MethodPatch
			if in.Name != "" {
				body["name"] = in.Name
			}
			if in.Color != "" {
				body["color"] = in.Color
			}
			if in.Description != nil {
				body["description"] = *in.Description
			}
			if in.ClosesIssue != nil {
				body["closes_issue"] = *in.ClosesIssue
			}
			err = sub("options", in.Option, "option")
		case "delete_option":
			method, body = http.MethodDelete, nil
			err = sub("options", in.Option, "option")
		case "add_iterations":
			to += "/iterations"
			body = map[string]any{"count": in.Count}
		case "edit_iteration":
			method = http.MethodPatch
			if in.Title != "" {
				body["title"] = in.Title
			}
			if in.StartsOn != "" {
				body["starts_on"] = in.StartsOn
			}
			if in.Days != 0 {
				body["days"] = in.Days
			}
			err = sub("iterations", in.Iteration, "iteration")
		case "delete_iteration":
			method, body = http.MethodDelete, nil
			err = sub("iterations", in.Iteration, "iteration")
		case "roll_iteration":
			err = sub("iterations", in.Iteration, "iteration")
			to += "/rollover"
			body = map[string]any{"to": in.To}
		default:
			return "", errors.New("«action» desconocida")
		}
		if err != nil {
			return "", err
		}
		if method == http.MethodDelete && in.ConfirmValues != nil {
			to += "?confirm_values=" + strconv.Itoa(*in.ConfirmValues)
		}
	}
	var payload any
	if body != nil {
		payload = body
	}
	var made struct {
		ID   string `json:"id"`
		URL  string `json:"url"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"` // las iteraciones añadidas
	}
	var into any // solo lo que crea devuelve algo que leer
	switch in.Action {
	case "create", "add_option", "add_iterations":
		into = &made
	}
	if err := s.call(ctx, method, to, payload, into); err != nil {
		return "", err
	}
	switch {
	case in.Action == "create" && made.ID != "":
		return "Creado el campo " + made.ID + "." + boardNext(made.URL, "Ponlo en un ítem con change_board_item; las opciones, con edit_board_field (action=add_option)."), nil
	case in.Action == "add_option" && made.ID != "":
		return "Añadida la opción " + made.ID + "." + boardNext("", "Pásala a un ítem con change_board_item."), nil
	case len(made.Data) > 0:
		ids := make([]string, 0, len(made.Data))
		for _, x := range made.Data {
			ids = append(ids, x.ID)
		}
		return "Añadidas las iteraciones " + strings.Join(ids, ", ") + "." + boardNext("", "Pon un ítem en una con change_board_item."), nil
	}
	return "Hecho (get_board enseña cómo quedó).", nil
}

func (s *session) editBoardView(ctx context.Context, in boardViewEditInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	views := path + "/views"
	if in.Mine {
		views = path + "/my-views"
	}
	body := map[string]any{}
	for k, v := range map[string]*string{"name": in.Name, "filter": in.Filter, "sort": in.Sort, "group": in.Group, "field": in.Field, "dates": in.Dates, "start": in.Start, "scale": in.Scale} {
		if v != nil {
			body[k] = *v
		}
	}
	if in.Desc != nil {
		body["desc"] = *in.Desc
	}
	if in.Columns != nil {
		body["columns"] = *in.Columns
	}
	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	switch in.Action {
	case "create":
		body["layout"] = in.Layout
		if err := s.post(ctx, views, body, &out); err != nil {
			return "", err
		}
		return "Creada la vista " + out.ID + "." + boardNext(out.URL, "Para dejarla como la tuya: edit_board_view (action=default, view="+out.ID+")."), nil
	case "default":
		if err := s.call(ctx, http.MethodPut, path+"/default-view", map[string]any{"view": in.View}, nil); err != nil {
			return "", err
		}
		return "Guardada la vista en la que se te abre.", nil
	case "update", "delete":
		id, err := boardSeg(in.View, "view")
		if err != nil {
			return "", err
		}
		method, payload := http.MethodPatch, any(body)
		if in.Action == "delete" {
			method, payload = http.MethodDelete, nil
		}
		if err := s.call(ctx, method, views+"/"+id, payload, nil); err != nil {
			return "", err
		}
		return "Hecho.", nil
	}
	return "", errors.New("«action» es create, update, delete o default")
}

func (s *session) setBoardRule(ctx context.Context, in boardRuleInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	trig, err := boardSeg(in.Trigger, "trigger")
	if err != nil {
		return "", err
	}
	if in.Field == "" && in.Option == "" {
		if err := s.call(ctx, http.MethodDelete, path+"/rules/"+trig, nil, nil); err != nil {
			return "", err
		}
		return "Quitada la regla.", nil
	}
	if err := s.call(ctx, http.MethodPut, path+"/rules/"+trig, map[string]any{"field": in.Field, "option": in.Option}, nil); err != nil {
		return "", err
	}
	return "Guardada la regla.", nil
}
