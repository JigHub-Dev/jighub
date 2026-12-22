package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// add registra una herramienta que contesta texto. Un error sale como resultado con isError: el agente lo lee y corrige.
func add[In any](srv *mcp.Server, name, title, desc string, readOnly bool, run func(context.Context, In) (string, error)) {
	no := false
	mcp.AddTool(srv, &mcp.Tool{Name: name, Title: title, Description: desc,
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: readOnly, DestructiveHint: &no, OpenWorldHint: &no}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, err := run(ctx, in)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil, nil
		})
}

func register(srv *mcp.Server, s *session) {
	add(srv, "my_work", "Mi trabajo", "Quién eres, los issues abiertos que tienes asignados, tus avisos y los proyectos que ves.", true, s.myWork)
	add(srv, "get_issue", "Leer un issue", "Un issue con su descripción, comentarios, dependencias y los cambios @N que lo mencionan.", true, s.getIssue)
	add(srv, "comment", "Comentar", "Comenta en un issue, una propuesta o un cambio @N (di solo uno). En propuestas y cambios, thread_id responde a un hilo y path+line+side comenta una línea.", false, s.comment)
	add(srv, "open_issue", "Abrir un issue", "Crea un issue en un proyecto. Busca antes en my_work para no duplicar. Con `template` y `fields` (ver issue_templates) se abre con una plantilla.", false, s.openIssue)
	add(srv, "issue_templates", "Plantillas de issue", "Las plantillas de un proyecto con sus campos (obligatorios y opciones). Úsala antes de open_issue si el proyecto exige plantilla.", true, s.issueTemplates)
	add(srv, "trunk_status", "Estado del tronco", "Sin change: punta, verde o rojo, incidente, últimas corridas y cambios. Con change: la ficha de ese @N (motivo, notas, archivos, verificación).", true, s.trunkStatus)
	add(srv, "get_review", "Leer una revisión", "La revisión de un cambio @N o de una propuesta (di solo uno): qué cambia, veredictos y conversación. Con path, además el diff de ese archivo.", true, s.getReview)
	add(srv, "answer_review", "Revisar un cambio", "Deja tu revisión de un @N ya entrado: «ok», «concern» (reparo, con body) o «resolve» (cierra el reparo review_id explicando en body). No puedes dar «ok» a un cambio tuyo, de la persona que responde por ti o de otro agente suyo; «concern» sí. Para contestar en la conversación usa comment. No aprueba zonas protegidas. El body de «ok» y «concern» se copia a la historia del proyecto y allí no se puede borrar.", false, s.answerReview)
	add(srv, "propose_change", "Proponer un cambio", "Crea una propuesta con archivos completos o un parche unificado sobre base_tx, sin entrar al tronco. Con proposal, sube una versión nueva de la tuya (version dice de cuál partiste; si ya hay otra, no se sube); con proposal y sin files ni patch, cambia solo su título o descripción.", false, s.proposeChange)
}

// ---- formas de la API ----

type person struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind"`
}

func (p person) String() string {
	if p.Kind == "agent" {
		return "@" + p.Handle + " (agente)"
	}
	return "@" + p.Handle
}

type ref struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

type issue struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	Kind      string   `json:"kind"`
	State     string   `json:"state"`
	Status    string   `json:"status"`
	Locked    bool     `json:"locked"`
	Author    person   `json:"author"`
	Assignees []person `json:"assignees"`
	Labels    []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Milestone string    `json:"milestone"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
	Org       string    `json:"org"`
	Project   string    `json:"project"`
	Body      string    `json:"body"`
	Thread    []comment `json:"thread"`
	Lands     []struct {
		Tx     uint64 `json:"tx"`
		Rel    string `json:"rel"`
		State  string `json:"state"`
		Motive string `json:"motive"`
		// Project es el proyecto del @N cuando no es el del issue (`fixes otro#12`).
		Project string `json:"project"`
	} `json:"lands"`
	MovedTo *struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
	} `json:"moved_to"`
	SubIssues []ref `json:"sub_issues"`
	BlockedBy []ref `json:"blocked_by"`
	Parent    int   `json:"parent"`
}

type comment struct {
	ID        string    `json:"id"`
	Author    person    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	Reply     bool      `json:"reply"`
	Anchor    *struct {
		Path string `json:"path"`
		Side string `json:"side"`
		Line int    `json:"line"`
	} `json:"anchor"`
}

type thread struct {
	ID       string    `json:"id"`
	Resolved bool      `json:"resolved"`
	Comments []comment `json:"comments"`
}

type change struct {
	Tx        uint64     `json:"tx"`
	Kind      string     `json:"kind"`
	Agent     string     `json:"agent"`
	Motive    string     `json:"motive"`
	Files     int        `json:"files"`
	Review    string     `json:"review"`
	CreatedAt *time.Time `json:"created_at"`
}

// ---- herramientas ----

func (s *session) myWork(ctx context.Context, in textInput) (string, error) {
	t := newText(ctx, in)
	var me struct {
		Handle string `json:"handle"`
		Kind   string `json:"kind"`
		Orgs   []struct {
			Slug string `json:"slug"`
			Role string `json:"role"`
		} `json:"orgs"`
	}
	// Cada parte depende de un permiso distinto: la que falte se dice y las demás salen.
	if err := s.get(ctx, "/api/v1/user", &me); err != nil {
		t.line("Quién eres: %s", err)
	} else {
		var orgs []string
		for _, o := range me.Orgs {
			orgs = append(orgs, o.Slug+" ("+o.Role+")")
		}
		t.line("Eres %s. Organizaciones: %s", person{me.Handle, me.Kind}, strings.Join(orgs, ", "))
	}

	var is page[issue]
	if err := s.get(ctx, "/api/v1/issues?limit=20&q="+url.QueryEscape("is:open asignado:yo"), &is); err != nil {
		t.line("\nIssues asignados: %s", err)
	} else {
		t.line("\nIssues abiertos asignados a ti: %d", len(is.Data))
		t.open()
		for _, i := range is.Data {
			state := ""
			if i.Status != "" {
				state = " [" + i.Status + "]"
			}
			t.line("- %s/%s#%d %s%s", i.Org, i.Project, i.Number, t.inline(i.Title, 100), state)
		}
		t.close()
		is.more(t)
	}

	var ns page[struct {
		Title   string `json:"title"`
		Project string `json:"project"`
		Tx      *int64 `json:"tx"`
		URL     string `json:"url"`
		State   string `json:"state"`
	}]
	if err := s.get(ctx, "/api/v1/user/notifications?limit=10", &ns); err != nil {
		t.line("\nAvisos: %s", err)
	} else if len(ns.Data) > 0 {
		t.line("\nAvisos:")
		t.open()
		for _, n := range ns.Data {
			t.line("- %s %s", t.inline(n.Title, 120), n.URL)
		}
		t.close()
		ns.more(t)
	}

	var ps page[struct {
		Org         string `json:"org"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
		Role        string `json:"role"`
	}]
	if err := s.get(ctx, "/api/v1/projects?limit=30", &ps); err != nil {
		t.line("\nProyectos: %s", err)
	} else {
		t.line("\nProyectos:")
		t.open()
		for _, p := range ps.Data {
			d := ""
			if p.Description != "" {
				d = " — " + t.inline(p.Description, 70)
			}
			t.line("- %s/%s%s", p.Org, p.Slug, d)
		}
		t.close()
		ps.more(t)
	}
	return t.finish(), nil
}

type issueRef struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue"`
	textInput
}

func (s *session) getIssue(ctx context.Context, in issueRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var i issue
	if err := s.get(ctx, base+"/issues/"+strconv.Itoa(in.Number), &i); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.inProject(i.URL)
	t.line("%s#%d", in.Project, i.Number)
	org, _, _ := strings.Cut(strings.Trim(strings.TrimSpace(in.Project), "/"), "/") // lo de otro proyecto es de la misma
	if m := i.MovedTo; m != nil {
		t.line("Se transfirió a %s/%s#%d: sigue allí.", org, m.Project, m.Number)
	}
	var who, labels []string
	for _, a := range i.Assignees {
		who = append(who, t.who(a))
	}
	for _, l := range i.Labels {
		labels = append(labels, l.Name)
	}
	t.line("%s · %s", i.Kind, strings.TrimSpace(i.State+" "+i.Status))
	t.open() // los nombres también los escribió alguien: los de un issue importado vienen de fuera
	t.line("de %s · asignado: %s", t.who(i.Author), orNone(who))
	if len(labels) > 0 || i.Milestone != "" {
		t.line("etiquetas: %s · hito: %s", orDash(t.inline(strings.Join(labels, ", "), 400)), orDash(t.inline(i.Milestone, 100)))
	}
	t.close()
	if i.Locked {
		t.line("La conversación está bloqueada.")
	}
	if i.Parent > 0 {
		t.line("Parte de #%d", i.Parent)
	}
	refs := func(label string, rs []ref) {
		for _, r := range rs {
			t.line("%s #%d (%s):", label, r.Number, r.State)
			t.open()
			t.line("  %s", t.inline(r.Title, 80))
			t.close()
		}
	}
	refs("Lo bloquea", i.BlockedBy)
	refs("Sub-issue", i.SubIssues)
	for _, l := range i.Lands {
		if l.Tx == 0 {
			continue
		}
		where := ""
		if l.Project != "" { // sin esto se leería el @N de este proyecto, que es otro cambio
			where = org + "/" + l.Project
		}
		t.line("%s@%d (%s, %s):", where, l.Tx, l.Rel, l.State)
		t.open()
		t.line("  %s", t.inline(l.Motive, 120))
		t.close()
	}
	t.line("\nTítulo y descripción:")
	t.open()
	t.line("  %s", t.inline(i.Title, 200))
	t.markdown(i.Body, 4000)
	t.close()
	cs := i.Thread
	if n := len(cs) - 12; n > 0 {
		t.line("\n(%d comentarios anteriores omitidos; están en %s)", n, i.URL)
		cs = cs[n:]
	}
	for _, c := range cs {
		arrow := ""
		if c.Reply {
			arrow = "↳ "
		}
		t.line("\n%sComentario, %s:", arrow, day(c.CreatedAt))
		t.open()
		t.line("de %s:", t.who(c.Author))
		t.markdown(c.Body, 1200)
		t.close()
	}
	t.line("\n%s", i.URL)
	return t.finish(), nil
}

type commentInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Body     string `json:"body" jsonschema:"texto en Markdown"`
	Issue    int    `json:"issue,omitempty" jsonschema:"número del issue"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	ThreadID string `json:"thread_id,omitempty" jsonschema:"hilo al que respondes (propuesta o cambio)"`
	Path     string `json:"path,omitempty" jsonschema:"archivo, para comentar una línea"`
	Line     int    `json:"line,omitempty"`
	Side     string `json:"side,omitempty" jsonschema:"old o new"`
}

func (s *session) comment(ctx context.Context, in commentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	n := 0
	for _, set := range []bool{in.Issue > 0, in.Proposal > 0, in.Change > 0} {
		if set {
			n++
		}
	}
	if n != 1 {
		return "", errors.New("di exactamente uno: issue, proposal o change")
	}
	body := map[string]any{"body": in.Body}
	if in.Issue > 0 {
		if in.ThreadID != "" || in.Path != "" {
			return "", errors.New("los issues no tienen hilos ni líneas: quita thread_id y path")
		}
		err = s.post(ctx, base+"/issues/"+strconv.Itoa(in.Issue)+"/comments", body, nil)
		return "Comentado en " + in.Project + "#" + strconv.Itoa(in.Issue) + ".", err
	}
	if in.ThreadID != "" {
		body["thread_id"] = in.ThreadID
	}
	if in.Path != "" {
		if in.Side == "" {
			in.Side = "new"
		}
		body["path"], body["line"], body["side"] = in.Path, in.Line, in.Side
	}
	if in.Proposal > 0 {
		err = s.post(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"/comments", body, nil)
		return "Comentado en la propuesta " + in.Project + "#" + strconv.Itoa(in.Proposal) + ".", err
	}
	tx := strconv.FormatUint(in.Change, 10)
	err = s.post(ctx, base+"/changes/"+tx+"/comments", body, nil)
	return "Comentado en " + in.Project + " @" + tx + ".", err
}

type openIssueInput struct {
	Project   string         `json:"project" jsonschema:"organización/proyecto"`
	Title     string         `json:"title"`
	Body      string         `json:"body,omitempty" jsonschema:"descripción en Markdown"`
	Kind      string         `json:"kind,omitempty" jsonschema:"bug, feature o task"`
	Labels    []string       `json:"labels,omitempty"`
	Assignees []string       `json:"assignees,omitempty" jsonschema:"handles sin @"`
	Template  string         `json:"template,omitempty" jsonschema:"plantilla (ver issue_templates)"`
	Fields    map[string]any `json:"fields,omitempty" jsonschema:"campos del formulario por id: texto, o lista en selección múltiple y casillas"`
}

func (s *session) openIssue(ctx context.Context, in openIssueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{"title": in.Title, "body": in.Body}
	if in.Kind != "" {
		body["kind"] = in.Kind
	}
	if len(in.Labels) > 0 {
		body["labels"] = in.Labels
	}
	if len(in.Assignees) > 0 {
		body["assignees"] = in.Assignees
	}
	if in.Template != "" {
		body["template"] = in.Template
	}
	if len(in.Fields) > 0 {
		body["fields"] = in.Fields
	}
	var i issue
	if err := s.post(ctx, base+"/issues", body, &i); err != nil {
		return "", err
	}
	t := &text{}
	t.line("Creado %s#%d %s", in.Project, i.Number, i.URL)
	// La API ignora etiquetas y asignados de quien no puede clasificar: que no se dé por hecho.
	if len(in.Labels) > 0 && len(i.Labels) == 0 || len(in.Assignees) > 0 && len(i.Assignees) == 0 {
		t.line("No se pusieron etiquetas ni asignados: hace falta permiso para clasificar (project.land).")
	}
	return t.finish(), nil
}

type trunkInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Change  uint64 `json:"change,omitempty" jsonschema:"N de un cambio @N, para ver su ficha"`
	textInput
}

func (s *session) trunkStatus(ctx context.Context, in trunkInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Change > 0 {
		if _, err := s.changeSheet(ctx, t, base, in.Change); err != nil {
			return "", err
		}
		return t.finish(), nil
	}
	var tr struct {
		Tip        uint64  `json:"tip"`
		Green      *uint64 `json:"green"`
		GreenFull  *uint64 `json:"green_full"`
		Status     string  `json:"status"`
		Unverified int     `json:"unverified"`
		Verifying  bool    `json:"verifying"`
		Agents     int     `json:"agents_working"`
		URL        string  `json:"url"`
	}
	if err := s.get(ctx, base+"/trunk", &tr); err != nil {
		return "", err
	}
	status := map[string]string{"green": "verde", "red": "rojo", "unverified": "sin verificar"}[tr.Status]
	t.line("%s: tronco @%d, %s. Verde: %s (completo: %s). Sin verificar: %d. Agentes trabajando: %d.",
		in.Project, tr.Tip, status, at(tr.Green), at(tr.GreenFull), tr.Unverified, tr.Agents)
	var v struct {
		Running  bool `json:"running"`
		Incident *struct {
			ID      int64    `json:"id"`
			Summary string   `json:"summary"`
			Suspect []uint64 `json:"suspects"`
			Tests   []string `json:"tests"`
			Agent   string   `json:"responsible_agent"`
		} `json:"incident"`
	}
	if err := s.get(ctx, base+"/verification", &v); err != nil {
		t.line("Verificación: %s", err)
	} else {
		if v.Running || tr.Verifying {
			t.line("Hay una corrida en marcha.")
		}
		if i := v.Incident; i != nil {
			t.line("Incidente #%d. Sospechosos: %s.", i.ID, txs(i.Suspect))
			t.open()
			t.line("Responsable: %s", orDash(t.inline(i.Agent, 80)))
			t.line("  %s", t.inline(i.Summary, 200))
			if len(i.Tests) > 0 {
				t.line("  Fallan: %s", t.inline(strings.Join(i.Tests, ", "), 400))
			}
			t.close()
		}
	}
	var runs page[struct {
		OK       bool      `json:"ok"`
		Scope    string    `json:"scope"`
		Tip      uint64    `json:"tip"`
		Duration int64     `json:"duration_ms"`
		At       time.Time `json:"at"`
	}]
	if err := s.get(ctx, base+"/verification/runs?limit=3", &runs); err == nil && len(runs.Data) > 0 {
		t.line("\nÚltimas corridas:")
		for _, r := range runs.Data {
			res := "pasó"
			if !r.OK {
				res = "falló"
			}
			t.line("- @%d %s: %s en %s, %s", r.Tip, r.Scope, res, (time.Duration(r.Duration) * time.Millisecond).Round(time.Second), day(r.At))
		}
	}
	var cs page[change]
	if err := s.get(ctx, base+"/changes?limit=8", &cs); err != nil {
		return "", err
	}
	if len(cs.Data) > 0 {
		t.line("\nÚltimos cambios:")
		t.open()
		for _, c := range cs.Data {
			t.line("- @%d %s: %s (%d arch.)", c.Tx, t.inline(c.Agent, 80), t.inline(c.Motive, 140), c.Files)
		}
		t.close()
	}
	t.line("\n%s", tr.URL)
	return t.finish(), nil
}

type changeSheet struct {
	change
	Says struct {
		Task  string `json:"task"`
		Notes string `json:"notes"`
	} `json:"agent_says"`
	Saw struct {
		Check *struct {
			Cmd string `json:"cmd"`
			OK  bool   `json:"ok"`
		} `json:"check"`
		RevertedBy any `json:"reverted_by"`
	} `json:"server_saw"`
	Changed []struct {
		Path string `json:"path"`
		Op   string `json:"op"`
	} `json:"changed_files"`
	Description string `json:"description"`
	URL         string `json:"url"`
}

// changeSheet escribe la ficha de un @N: lo que dijo quien lo hizo aparte de lo que vio el servidor.
func (s *session) changeSheet(ctx context.Context, t *text, base string, tx uint64) (changeSheet, error) {
	var c changeSheet
	if err := s.get(ctx, base+"/changes/"+strconv.FormatUint(tx, 10)+"?limit=40", &c); err != nil {
		return c, err
	}
	t.inProject(c.URL)
	t.line("@%d %s · revisión: %s", c.Tx, c.Kind, c.Review)
	t.open()
	t.line("Agente: %s", t.inline(c.Agent, 80))
	t.line("Motivo: %s", t.inline(c.Motive, 500))
	if c.Says.Task != "" {
		t.line("Tarea: %s", t.inline(c.Says.Task, 200))
	}
	if c.Says.Notes != "" {
		t.line("Notas del agente:")
		t.markdown(c.Says.Notes, 2000)
	}
	if c.Description != "" {
		t.line("Descripción:")
		t.markdown(c.Description, 2000)
	}
	t.close()
	if k := c.Saw.Check; k != nil {
		res := "pasó"
		if !k.OK {
			res = "falló"
		}
		t.line("Comprobación del servidor: %s", res)
		t.open()
		t.line("%s", t.inline(k.Cmd, 120))
		t.close()
	}
	if c.Saw.RevertedBy != nil {
		t.line("Este cambio fue revertido.")
	}
	total := max(c.Files, len(c.Changed)) // la ficha trae solo los primeros
	t.line("Archivos (%d):", total)
	t.open()
	for _, f := range c.Changed {
		t.line("  %s %s", f.Op, t.path(f.Path))
	}
	if more := total - len(c.Changed); more > 0 {
		t.line("  … y %d más", more)
	}
	t.close()
	t.line("%s", c.URL)
	return c, nil
}

type reviewInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Path     string `json:"path,omitempty" jsonschema:"archivo cuyo diff quieres ver"`
	textInput
}

const diffLimit = 12000

func (s *session) getReview(ctx context.Context, in reviewInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if (in.Change > 0) == (in.Proposal > 0) {
		return "", errors.New("di exactamente uno: change o proposal")
	}
	t := newText(ctx, in.textInput)
	var comments string
	if in.Change > 0 {
		sheet := base + "/changes/" + strconv.FormatUint(in.Change, 10)
		if _, err := s.changeSheet(ctx, t, base, in.Change); err != nil {
			return "", err
		}
		var rv page[struct {
			ID         string `json:"id"`
			State      string `json:"state"`
			Reviewer   string `json:"reviewer"`
			Body       string `json:"body"`
			Open       bool   `json:"open"`
			Resolution string `json:"resolution"`
		}]
		// Vienen de la más vieja a la más nueva: lo que no quepa puede ser un reparo abierto.
		s.drop()
		if err := s.get(ctx, sheet+"/reviews?limit=100", &rv); err != nil {
			return "", err
		}
		for _, r := range rv.Data {
			state := r.State
			if r.State == "concern" {
				state = "reparo resuelto"
				if r.Open {
					state = "reparo abierto (review_id " + r.ID + ")"
				}
			}
			t.line("\nRevisión: %s", state)
			t.open()
			t.line("de @%s:", t.inline(r.Reviewer, 80))
			// La nota de jig solo enlaza aquí: de un reparo abierto va el texto casi entero, no un resumen.
			limit := 1200
			if r.Open {
				limit = diffLimit
			}
			t.markdown(r.Body, limit)
			if r.Resolution != "" {
				t.line("Resuelto: %s", t.inline(r.Resolution, 300))
			}
			t.close()
		}
		rv.more(t)
		comments = sheet + "/comments"
		if in.Path != "" {
			var d struct {
				Files []struct {
					Path string `json:"path"`
					Diff string `json:"diff"`
					Note string `json:"note"`
				} `json:"files"`
			}
			s.drop()
			if err := s.get(ctx, sheet+"/diff?path="+url.QueryEscape(in.Path), &d); err != nil {
				return "", err
			}
			for _, f := range d.Files {
				t.open()
				t.line("Diff de %s:", t.path(f.Path))
				t.code(f.Diff+f.Note, diffLimit)
				t.close()
			}
		}
	} else {
		pr := base + "/proposals/" + strconv.Itoa(in.Proposal)
		var p struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			State   string `json:"state"`
			Version int    `json:"version"`
			BaseTx  uint64 `json:"base_tx"`
			Author  string `json:"author"`
			Body    string `json:"body"`
			URL     string `json:"url"`
			Changes []struct {
				Path    string `json:"path"`
				Op      string `json:"op"`
				Added   int    `json:"added"`
				Removed int    `json:"removed"`
				Diff    string `json:"diff"`
				Note    string `json:"note"`
			} `json:"changes"`
			Checks []struct {
				Name  string `json:"name"`
				State string `json:"state"`
			} `json:"checks"`
		}
		q := ""
		if in.Path != "" {
			q = "?diff=" + url.QueryEscape(in.Path)
		}
		if err := s.get(ctx, pr+q, &p); err != nil {
			return "", err
		}
		t.inProject(p.URL)
		t.line("Propuesta #%d · %s · versión %d sobre @%d", p.Number, p.State, p.Version, p.BaseTx)
		t.open()
		t.line("de @%s", t.inline(p.Author, 80))
		t.line("  %s", t.inline(p.Title, 200))
		t.markdown(p.Body, 2000)
		t.close()
		if len(p.Checks) > 0 {
			t.open()
			for _, c := range p.Checks {
				t.line("Comprobación %s: %s", t.inline(c.Name, 80), c.State)
			}
			t.close()
		}
		if len(p.Changes) > 0 {
			t.open()
			for _, c := range p.Changes {
				t.line("  %s %s (+%d −%d) %s", c.Op, t.path(c.Path), c.Added, c.Removed, t.inline(c.Note, 200))
			}
			t.close()
		}
		for _, c := range p.Changes {
			if c.Diff != "" {
				t.open()
				t.line("Diff de %s:", t.path(c.Path))
				t.code(c.Diff, diffLimit)
				t.close()
			}
		}
		t.line("%s", p.URL)
		comments = pr + "/comments"
	}
	var th page[thread]
	s.drop()
	if err := s.get(ctx, comments+"?limit=30", &th); err != nil {
		return "", err
	}
	for _, h := range th.Data {
		where := ""
		if len(h.Comments) > 0 && h.Comments[0].Anchor != nil {
			a := h.Comments[0].Anchor
			where = ", en una línea (" + a.Side + ")"
		}
		done := ""
		if h.Resolved {
			done = ", resuelto"
		}
		t.line("\nHilo %s%s%s:", h.ID, where, done)
		if len(h.Comments) > 0 && h.Comments[0].Anchor != nil {
			t.open()
			t.line("%s:%d", t.path(h.Comments[0].Anchor.Path), h.Comments[0].Anchor.Line)
			t.close()
		}
		for _, c := range h.Comments {
			t.line(" Comentario, %s:", day(c.CreatedAt))
			t.open()
			t.line("de %s:", t.who(c.Author))
			t.markdown(c.Body, 1000)
			t.close()
		}
	}
	th.more(t)
	return t.finish(), nil
}

type answerInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Change   uint64 `json:"change" jsonschema:"N del cambio @N"`
	Verdict  string `json:"verdict" jsonschema:"ok, concern o resolve"`
	Body     string `json:"body,omitempty" jsonschema:"obligatorio en concern y resolve"`
	ReviewID string `json:"review_id,omitempty" jsonschema:"reparo que cierras con resolve"`
}

func (s *session) answerReview(ctx context.Context, in answerInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	tx := strconv.FormatUint(in.Change, 10)
	switch in.Verdict {
	case "ok", "concern":
		err = s.post(ctx, base+"/changes/"+tx+"/reviews", map[string]any{"state": in.Verdict, "body": in.Body}, nil)
		return "Revisión de @" + tx + " guardada: " + in.Verdict + ".", err
	case "resolve":
		if in.ReviewID == "" || strings.TrimSpace(in.Body) == "" {
			return "", errors.New("resolve necesita review_id y body")
		}
		err = s.call(ctx, http.MethodPost, base+"/reviews/"+url.PathEscape(in.ReviewID)+"/resolve", map[string]any{"resolution": in.Body}, nil)
		return "Reparo resuelto.", err
	}
	return "", errors.New("verdict es ok, concern o resolve")
}

type fileInput struct {
	Path       string `json:"path"`
	Content    string `json:"content,omitempty" jsonschema:"contenido completo del archivo"`
	Delete     bool   `json:"delete,omitempty"`
	Executable bool   `json:"executable,omitempty"`
}

type proposeInput struct {
	Project  string      `json:"project" jsonschema:"organización/proyecto"`
	Title    string      `json:"title,omitempty" jsonschema:"obligatorio al crear"`
	Body     string      `json:"body,omitempty" jsonschema:"por qué, en Markdown"`
	BaseTx   uint64      `json:"base_tx,omitempty" jsonschema:"el @N del que partiste (lo da trunk_status); obligatorio con files o patch"`
	Files    []fileInput `json:"files,omitempty" jsonschema:"archivos completos; o usa patch"`
	Patch    string      `json:"patch,omitempty" jsonschema:"diff unificado; o usa files"`
	Draft    bool        `json:"draft,omitempty"`
	Proposal int         `json:"proposal,omitempty" jsonschema:"tu propuesta, para subir otra versión"`
	Note     string      `json:"note,omitempty" jsonschema:"qué cambió en esta versión"`
	Version  int         `json:"version,omitempty" jsonschema:"con proposal y files o patch, obligatorio: la versión de la que partiste (la da get_review)"`
}

func (s *session) proposeChange(ctx context.Context, in proposeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Proposal > 0 && len(in.Files) == 0 && in.Patch == "" {
		return s.rewriteProposal(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal), in)
	}
	if (len(in.Files) == 0) == (in.Patch == "") {
		return "", errors.New("manda files o patch, uno de los dos")
	}
	if in.BaseTx == 0 {
		return "", errors.New("falta base_tx: el @N del que partiste")
	}
	if in.Proposal > 0 && in.Version <= 0 {
		return "", errors.New("falta version: la versión de la propuesta de la que partiste (la da get_review)")
	}
	var p struct {
		Number  int    `json:"number"`
		State   string `json:"state"`
		Version int    `json:"version"`
		Files   int    `json:"files"`
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
		URL     string `json:"url"`
	}
	path := base + "/proposals"
	body := map[string]any{"title": in.Title, "body": in.Body, "base_tx": in.BaseTx, "files": in.Files, "patch": in.Patch, "draft": in.Draft, "note": in.Note}
	if in.Proposal > 0 {
		path += "/" + strconv.Itoa(in.Proposal) + "/versions"
		body["version"] = in.Version
	}
	if err := s.post(ctx, path, body, &p); err != nil {
		return "", err
	}
	t := &text{}
	t.line("Propuesta #%d, versión %d (%s): %d archivos, +%d −%d. %s", p.Number, p.Version, p.State, p.Files, p.Added, p.Removed, p.URL)
	return t.finish(), nil
}

type templatesInput struct {
	textInput
	Project string `json:"project" jsonschema:"organización/proyecto"`
}

func (s *session) issueTemplates(ctx context.Context, in templatesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var cat struct {
		BlankEnabled bool `json:"blank_enabled"`
		Templates    []struct {
			Template, Name, About, Body string
			TitlePrefix                 string `json:"title_prefix"`
			Fields                      []struct {
				ID, Type, Label, Description string
				Required, Multiple           bool
				Options                      []string
			}
		}
	}
	if err := s.get(ctx, base+"/issue-templates", &cat); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if !cat.BlankEnabled {
		t.line("Este proyecto solo admite issues con plantilla.")
	}
	for _, tpl := range cat.Templates {
		// Todo lo de la plantilla lo escribe quien mantiene el proyecto en su repositorio.
		t.line("")
		t.open()
		t.line("template=%s: %s. %s", oneLine(t.path(tpl.Template), 100), t.inline(tpl.Name, 120), t.inline(tpl.About, 300))
		if tpl.TitlePrefix != "" {
			t.line(" Título: empieza por «%s».", t.inline(tpl.TitlePrefix, 80))
		}
		if tpl.Body != "" {
			t.line(" Texto inicial de body:")
			t.code(tpl.Body, 1000)
		}
		for _, f := range tpl.Fields {
			detail := f.Type
			if f.Required {
				detail += ", obligatorio"
			}
			if f.Multiple {
				detail += ", varias"
			}
			if len(f.Options) > 0 {
				detail += "; opciones: " + t.inline(strings.Join(f.Options, " | "), 600)
			}
			t.line(" fields.%s (%s): %s", t.inline(f.ID, 60), detail, t.inline(f.Label, 200))
		}
		t.close()
	}
	return t.finish(), nil
}

func (s *session) rewriteProposal(ctx context.Context, path string, in proposeInput) (string, error) {
	body := map[string]any{}
	if in.Title != "" {
		body["title"] = in.Title
	}
	if in.Body != "" {
		body["body"] = in.Body
	}
	if len(body) == 0 {
		return "", errors.New("manda title o body para cambiarlos, o files o patch para subir una versión")
	}
	var p struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		URL    string `json:"url"`
	}
	if err := s.call(ctx, http.MethodPatch, path, body, &p); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Propuesta #%d guardada. %s", p.Number, p.URL)
	t.open() // puede no ser el que se mandó: quien solo cambia la descripción recibe el que puso otra persona
	t.line("  %s", t.inline(p.Title, 200))
	t.close()
	return t.finish(), nil
}

// ---- ayudas ----

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "nadie"
	}
	return strings.Join(l, ", ")
}

func at(tx *uint64) string {
	if tx == nil {
		return "ninguno"
	}
	return "@" + strconv.FormatUint(*tx, 10)
}

func txs(l []uint64) string {
	var out []string
	for _, x := range l {
		out = append(out, "@"+strconv.FormatUint(x, 10))
	}
	return orNone(out)
}
