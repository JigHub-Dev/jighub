package terminal

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

type comentario struct {
	ID         string      `json:"id"`
	URL        string      `json:"url"`
	Author     quienEsJSON `json:"author"`
	Body       string      `json:"body"`
	HiddenText bool        `json:"hidden_text"`
	CreatedAt  time.Time   `json:"created_at"`
	Reply      bool        `json:"reply"` // va dentro de un hilo (solo discusiones)
	Anchor     *struct {
		Tx    uint64 `json:"tx"`
		Side  string `json:"side"`
		Path  string `json:"path"`
		Line  int    `json:"line"`
		Start int    `json:"start"`
		Cell  int    `json:"cell"`
	} `json:"anchor"`
}

func (p *peticion) comentario(c comentario) {
	donde := ""
	if c.Anchor != nil {
		donde = linea(c.Anchor.Path) + ":" + strconv.Itoa(c.Anchor.Line)
		if c.Anchor.Line == 0 {
			donde = linea(c.Anchor.Path) + p.tr(" (archivo entero)")
		}
		if c.Anchor.Start > 0 {
			donde = linea(c.Anchor.Path) + ":" + strconv.Itoa(c.Anchor.Start) + "-" + strconv.Itoa(c.Anchor.Line)
		}
		if c.Anchor.Cell > 0 {
			donde += p.tr(" (celda o fila ") + strconv.Itoa(c.Anchor.Cell) + ")"
		}
		if c.Anchor.Side == "old" {
			donde += p.tr(" (lado de antes)")
		}
	}
	id := ""
	if c.ID != "" {
		id = "id " + linea(c.ID)
	}
	if c.Reply {
		donde = p.tr("↳ en un hilo")
	}
	p.di("\n%s", partes(arroba(c.Author.Handle), fecha(c.CreatedAt), donde, id))
	p.escondido(c.HiddenText)
	p.cuerpo(c.Body)
}

type issue struct {
	Number     int         `json:"number"`
	Title      string      `json:"title"`
	HiddenText bool        `json:"hidden_text"`
	Kind       string      `json:"kind"`
	State      string      `json:"state"`
	Reason     string      `json:"state_reason"`
	Author     quienEsJSON `json:"author"`
	Labels     []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Assignees []quienEsJSON `json:"assignees"`
	Comments  int           `json:"comments"`
	Milestone string        `json:"milestone"`
	Type      string        `json:"type"`
	Estimate  string        `json:"estimate"`
	DueOn     string        `json:"due_on"`
	Overdue   bool          `json:"overdue"`
	Status    string        `json:"status"`
	Accepted  bool          `json:"accepted"` // quien mantiene lo aceptó: lo que pide «exige issue aceptado»
	URL       string        `json:"url"`
	Body      string        `json:"body"`
	Visto     string        `json:"text_version"`
	Thread    []comentario  `json:"thread"`
	Next      string        `json:"thread_next_cursor"`
	// Los cambios enlazados (issues_cierre.go).
	Lands []cambioDeIssue `json:"lands"`
	// Fijado, bloqueo y relaciones (issue_mas.go).
	Pinned      bool       `json:"pinned"`
	Locked      bool       `json:"locked"`
	LockReason  string     `json:"lock_reason"`
	DuplicateOf int        `json:"duplicate_of"`
	Parent      int        `json:"parent"`
	SubIssues   []issueRef `json:"sub_issues"`
	BlockedBy   []issueRef `json:"blocked_by"`
	// Con issues de otros proyectos, las que quien pregunta puede ver (issues_cross.go).
	Relations []relacionFuera `json:"project_relations"`
	// Padres de otro proyecto que fueron sustituidos, los que quien pregunta puede leer.
	PreviousParents  []padreAnterior      `json:"previous_parents"`
	PreviousBlockers []bloqueadorAnterior `json:"previous_blockers"`
	// Su sitio en la cola de agentes, para miembros.
	Queue *colaFila `json:"queue"`
	// AuthorRelation llega si se pide `author_relation` (quien_escribe.go).
	AuthorRelation *relacionDelAutor `json:"author_relation"`
	// Incomplete es lo que el detalle no pudo leer.
	Incomplete []string `json:"incomplete"`
	// Adónde se transfirió, si quien pregunta lo puede leer.
	MovedTo *struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		URL     string `json:"url"`
	} `json:"moved_to"`
}

func (p *peticion) issueLinea(i issue) {
	p.di("%s", partes(p.resumenIssue(i)...))
}

func (p *peticion) resumenIssue(i issue) []string {
	etiquetas := ""
	for _, l := range i.Labels {
		etiquetas += "[" + linea(l.Name) + "]"
	}
	aceptado := ""
	if i.Accepted {
		aceptado = p.tr("aceptado")
	}
	return []string{"#" + strconv.Itoa(i.Number), p.enClaro(i.State), aceptado, linea(i.Title), arroba(i.Author.Handle), etiquetas}
}

// issueFila es la línea de la lista: además, lo que hace falta para planificar sin abrir cada uno.
type issueFila struct {
	issue
	SubTotal  int  `json:"sub_issues_total"`
	SubClosed int  `json:"sub_issues_closed"`
	Blocked   bool `json:"blocked"`
}

func (p *peticion) issueFila(i issueFila) {
	p.di("%s", partes(p.camposDeFila(i)...))
}

// camposDeFila son las partes de esa línea; la primera es «#N».
func (p *peticion) camposDeFila(i issueFila) []string {
	campos := p.resumenIssue(i.issue)
	if i.Milestone != "" {
		campos = append(campos, p.tr("hito: ")+linea(i.Milestone))
	}
	var de []string
	for _, a := range i.Assignees {
		de = append(de, arroba(a.Handle))
	}
	if len(de) > 0 {
		campos = append(campos, p.tr("responsables: ")+strings.Join(de, " "))
	}
	if i.DueOn != "" {
		vence := p.tr("vence ") + linea(i.DueOn)
		if i.Overdue {
			vence += p.tr(" (vencido)")
		}
		campos = append(campos, vence)
	}
	if i.Estimate != "" {
		campos = append(campos, p.tr("estimación ")+linea(i.Estimate))
	}
	if i.Parent > 0 {
		campos = append(campos, p.tr("parte de #")+strconv.Itoa(i.Parent))
	}
	if i.SubTotal > 0 {
		campos = append(campos, "sub-issues "+strconv.Itoa(i.SubClosed)+"/"+strconv.Itoa(i.SubTotal))
	}
	if i.Blocked {
		campos = append(campos, p.tr("bloqueado"))
	}
	return campos
}

func (p *peticion) issues() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	filtros, err := p.calificadores([2]string{"etiqueta", "etiqueta"}, [2]string{"autor", "autor"}, [2]string{"responsable", "asignado"}, [2]string{"hito", "hito"})
	if err != nil {
		return err
	}
	estado := p.valores["estado"]
	if v, ok := p.valores["buscar"]; len(filtros) > 0 || estado != "" { // filtros_listas.go
		consulta, err := consultaDeIssues(estado, v, filtros)
		if err != nil {
			return err
		}
		q.Set("q", consulta)
	} else if ok {
		q.Set("q", v)
	}
	return lista(p, base+"/issues", q, "No hay issues que cumplan eso.", p.issueFila)
}

// issueRuta es /projects/o/p/issues/n.
func (p *peticion) issueRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/issues/" + n, err
}

func (p *peticion) issueVer() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if !p.json() { // con --json sale la respuesta tal cual, sin lo que solo se pide para pintarla
		q.Set("author_relation", "true")
	}
	return leer(p, ruta, q, func(i issue) {
		p.issueLinea(i)
		p.loNoLeido(i.Incomplete)
		p.diQuienEscribe(i.Author.Handle, i.AuthorRelation)
		if i.Reason != "" {
			p.di("Cerrado como %s.", p.enClaro(i.Reason))
		}
		if m := i.MovedTo; m != nil {
			p.di("Se movió a %s#%d: lee y comenta allí (%s).", linea(m.Project), m.Number, linea(m.URL))
		}
		for _, a := range i.Assignees {
			p.di("Responsable: %s", arroba(a.Handle))
		}
		p.clasificacion(i)
		if i.Queue != nil {
			p.filaCola(p.tr("En la cola: "), *i.Queue)
		}
		p.relaciones(i)
		p.cambiosDe(i)
		p.di("%s", linea(i.URL))
		p.escondido(i.HiddenText)
		p.cuerpo(i.Body)
		p.marcaDeTexto(i.Visto)
		for _, c := range i.Thread {
			p.comentario(c)
		}
		if i.Next != "" {
			p.di("\nHay más comentarios: --cursor %s", linea(i.Next))
		}
	})
}

func (p *peticion) issueAbrir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	in := map[string]any{"title": p.valores["titulo"]}
	if v, ok := p.valores["copia-de"]; ok {
		n, err := numero(strings.TrimPrefix(v, "#"), "--copia-de")
		if err != nil {
			return err
		}
		in["copy_of"] = n
	} else if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	if v := p.valores["desde-comentario"]; v != "" {
		in["from_comment"] = v
	}
	if texto != "" {
		in["body"] = texto
	}
	if v := p.valores["plantilla"]; v != "" {
		in["template"] = v
	}
	campos, err := p.respuestasDeFormulario()
	if err != nil {
		return err
	}
	if len(campos) > 0 {
		in["fields"] = campos
	}
	if err := p.alAbrir(in); err != nil {
		return err
	}
	type abierto struct {
		issue
		Warnings []string `json:"warnings"`
	}
	return hecho(p, http.MethodPost, base+"/issues", nil, in, func(i abierto) {
		p.di("Abierto el issue #%d: %s", i.Number, linea(i.URL))
		defer p.paraDeshacer("issue cerrar", p.args[0], strconv.Itoa(i.Number), "--motivo", "not_planned")
		p.clasificacion(i.issue)
		if i.Parent > 0 {
			p.di("Parte de #%d.", i.Parent)
		}
		for _, r := range i.BlockedBy {
			p.di("Lo bloquea #%d (%s).", r.Number, p.enClaro(r.State))
		}
		for _, w := range i.Warnings {
			p.di("Aviso: %s", linea(w))
		}
	})
}

// alAbrir añade a la petición de «issue abrir» la clasificación y las relaciones que se hayan dicho.
func (p *peticion) alAbrir(in map[string]any) error {
	for flag, campo := range map[string]string{"hito": "milestone", "tipo": "type", "estimacion": "estimate", "vence": "due_on"} {
		if v := strings.TrimSpace(p.valores[flag]); v != "" {
			in[campo] = v
		}
	}
	trozos := func(flag string) []string {
		var out []string
		for _, x := range strings.Split(p.valores[flag], ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	if v := trozos("etiquetas"); len(v) > 0 {
		in["labels"] = v
	}
	if v := trozos("responsables"); len(v) > 0 {
		for i := range v {
			v[i] = strings.TrimPrefix(v[i], "@")
		}
		in["assignees"] = v
	}
	if v := p.valores["padre"]; v != "" {
		n, err := numero(strings.TrimPrefix(v, "#"), "--padre")
		if err != nil {
			return err
		}
		in["parent"] = n
	}
	var bloquean []uint64
	for _, x := range trozos("bloqueado-por") {
		n, err := numero(strings.TrimPrefix(x, "#"), "--bloqueado-por")
		if err != nil {
			return err
		}
		bloquean = append(bloquean, n)
	}
	if len(bloquean) > 0 {
		in["blocked_by"] = bloquean
	}
	return nil
}

func (p *peticion) issueComentar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, map[string]string{"body": texto}, func(c publicado) {
		if c.ID == "" {
			p.di("Comentario publicado.")
			return
		}
		p.di("Comentario publicado (comentario %s).", linea(c.ID))
		if c.URL != "" {
			p.di("%s", linea(c.URL))
			p.di("Para corregirlo: %s issue comentario editar %s %s %s", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]), linea(c.ID))
			p.paraDeshacer("issue comentario borrar", p.args[0], p.args[1], c.ID)
		}
	})
}

func (p *peticion) issueEstado(in map[string]any) error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(i struct {
		issue
		Warnings []string `json:"warnings"` // p. ej. se cerró con sub-issues abiertos
	}) {
		p.di("El issue #%d quedó %s.", i.Number, p.enClaro(i.State))
		for _, w := range i.Warnings {
			p.di("Aviso: %s", linea(w))
		}
	})
}

func (p *peticion) issueCerrar() error {
	in := map[string]any{"state": "closed"}
	if err := p.atarCierre(in); err != nil {
		return err
	}
	switch m := p.valores["motivo"]; m {
	case "":
	case "resolved", "not_planned":
		in["state_reason"] = m
	default:
		return uso("--motivo es resolved o not_planned.")
	}
	if v, hay := p.valores["duplicado-de"]; hay {
		if p.valores["motivo"] != "" {
			return uso("--duplicado-de va sin --motivo.")
		}
		of, err := numero(strings.TrimPrefix(v, "#"), "--duplicado-de")
		if err != nil {
			return err
		}
		in["state_reason"], in["duplicate_of"] = "duplicate", of
	}
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.conComentario(ruta, func() error { return p.issueEstado(in) }) // con_comentario.go
}

func (p *peticion) issueReabrir() error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	in := map[string]any{"state": "open"}
	if texto != "" {
		in["comment"] = texto
	}
	return p.issueEstado(in)
}
