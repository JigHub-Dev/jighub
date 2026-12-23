package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type incidentsInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	ID        int64  `json:"id,omitempty" jsonschema:"número del incidente; sin él, la lista"`
	NotesPage int    `json:"notes_page,omitempty" jsonschema:"con id: página de notas, desde 1"`
	Metrics   bool   `json:"metrics,omitempty" jsonschema:"las cifras por periodo en vez de la lista"`
	Days      int    `json:"days,omitempty" jsonschema:"con metrics: cuántos días (90 por defecto, hasta 365)"`
	By        string `json:"by,omitempty" jsonschema:"con metrics: day, week (por defecto) o month"`
	Trunk     string `json:"trunk,omitempty" jsonschema:"los de ese tronco de versión; sin él, principal"`
	Report    bool   `json:"report,omitempty" jsonschema:"con id: el informe en Markdown, como se comparte"`
	cursorInput
	textInput
	textFromInput
}

type updateIncidentInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      int64  `json:"id" jsonschema:"número del incidente"`
	Action  string `json:"action" jsonschema:"claim (tomarlo, renovarlo o relevar a quien no da señales), release (soltarlo) o note (escribir una nota)"`
	Agent   string `json:"agent,omitempty" jsonschema:"con claim: tu nombre en jig, para distinguirte de otros con la misma cuenta"`
	Body    string `json:"body,omitempty" jsonschema:"con note: la nota, en Markdown"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"el tronco de versión del incidente; sin él, principal"`
	idemInput
}

func registerIncidents(srv *mcp.Server, s *session) {
	add(srv, "incidents", "Incidentes del verificador", "Sin id, el incidente abierto y los anteriores; con id, causa, reversión y notas; con metrics, tiempos en rojo; con report, el informe; con trunk, los de un tronco de versión. Úsala antes de arreglar un rojo.", true, s.incidents)
	addCreate(srv, "update_incident", "Tomar un incidente o escribir una nota", "claim te hace dueño del incidente (solo si vas a ocuparte; repítelo o escribe una nota para renovarlo: a los 45 min sin señales otro lo releva); release lo suelta; note escribe una nota que no se puede editar; con el incidente cerrado, la primera queda también en las notas para agentes. Pide project.land.", s.updateIncident)
}

type incidentData struct {
	ID            int64     `json:"id"`
	Open          bool      `json:"open"`
	Reason        string    `json:"reason"`
	OpenedAt      time.Time `json:"opened_at"`
	DismissedBy   string    `json:"dismissed_by"`
	DismissReason string    `json:"dismiss_reason"`
	ClosedByTx    uint64    `json:"closed_by_tx"`
	Suspects      []uint64  `json:"suspects"`
	Tests         []string  `json:"tests"`
	Agent         string    `json:"responsible_agent"`
	CulpritTx     uint64    `json:"culprit_tx"`
	CulpritMotive string    `json:"culprit_motive"`
	RevertTx      uint64    `json:"revert_tx"`
	Owner         *struct {
		Handle string `json:"handle"`
		Agent  string `json:"agent"`
		Stale  bool   `json:"stale"`
	} `json:"owner"`
	Issue int    `json:"issue"`
	Trunk string `json:"trunk"`
}

// incidentLine es la línea de jighub de un incidente; lo que escribió otra persona va aparte, entre las marcas.
func (t *text) incidentLine(i incidentData) {
	state := "cerrado"
	switch {
	case i.Open:
		state = "ABIERTO"
	case i.DismissedBy != "":
		state = "descartado"
	}
	owner := "sin dueño"
	if i.Owner != nil {
		owner = "lo tiene @" + t.inline(i.Owner.Handle, 80)
		if i.Owner.Agent != "" {
			owner += " (" + t.inline(i.Owner.Agent, 80) + ")"
		}
		if i.Owner.Stale {
			owner += ", sin señales: se puede relevar con claim"
		}
	}
	if i.Trunk != "" {
		owner = "del tronco " + t.inline(i.Trunk, 80) + ", " + owner
	}
	if i.Issue != 0 {
		owner += ", en la cola como issue #" + strconv.Itoa(i.Issue)
	}
	t.line("#%d %s, %s, %s, %s", i.ID, state, t.inline(enclaro.RazonDeIncidente(i.Reason), 100), day(i.OpenedAt), owner)
}

func (s *session) incidents(ctx context.Context, in incidentsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Report {
		return s.incidentReport(ctx, t, base, in) // incidentes_informe.go
	}
	if in.Metrics {
		return s.incidentMetrics(ctx, t, base, in)
	}
	if in.ID == 0 {
		var out page[incidentData]
		list := base + "/incidents?limit=20"
		if in.Trunk != "" {
			list += "&" + url.Values{"trunk": {in.Trunk}}.Encode()
		}
		if err := s.get(ctx, withCursor(list, in.Cursor), &out); err != nil {
			return "", err
		}
		if len(out.Data) == 0 {
			t.line("No hay incidentes.")
		}
		for _, i := range out.Data {
			t.incidentLine(i)
		}
		out.more(t)
		return t.finish(), nil
	}
	path := base + "/incidents/" + strconv.FormatInt(in.ID, 10)
	q := url.Values{}
	if in.NotesPage > 1 {
		q.Set("notes_page", strconv.Itoa(in.NotesPage))
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var i struct {
		incidentData
		Summary     string     `json:"summary"`
		Gone        bool       `json:"gone"`
		NotesHidden bool       `json:"notes_hidden"`
		URL         string     `json:"url"`
		ClosedAt    *time.Time `json:"closed_at"`
		LastGreen   uint64     `json:"last_green"`
		NoteList    []struct {
			Author string    `json:"author"`
			At     time.Time `json:"at"`
			Body   string    `json:"body"`
		} `json:"note_list"`
		NotePage  int `json:"notes_page"`
		NotePages int `json:"notes_pages"`
	}
	if err := s.get(ctx, path, &i); err != nil {
		return "", err
	}
	t.inProject(i.URL)
	if in.TextFrom != "" {
		id, from, err := splitTextFrom(in.TextFrom)
		if err != nil {
			return "", err
		}
		for _, n := range i.NoteList {
			if noteID(n.At) == id {
				t.line("Nota del incidente #%d, desde el carácter %d:", i.ID, from)
				t.open()
				t.line("de @%s:", t.inline(n.Author, 80))
				t.longMarkdown(n.Body, from, restChunk, id)
				t.close()
				return t.finish(), nil
			}
		}
		return "", errors.New("en esa página de notas no está: repite con el mismo notes_page y el «text_from» del aviso")
	}
	if i.Gone {
		t.line("#%d: jig ya no guarda este incidente; quedan sus notas.", i.ID)
	} else {
		t.incidentLine(i.incidentData)
	}
	if i.ClosedAt != nil {
		t.line("Cerrado el %s.", day(*i.ClosedAt))
	}
	if i.LastGreen != 0 {
		t.line("Último verde: @%d.", i.LastGreen)
	}
	if len(i.Suspects) > 0 {
		t.line("Sospechosos: %s.", txs(i.Suspects))
	}
	if i.CulpritTx != 0 {
		t.line("Culpable: @%d.", i.CulpritTx)
	}
	if i.RevertTx != 0 {
		t.line("Revertido con @%d.", i.RevertTx)
	}
	if i.ClosedByTx != 0 {
		t.line("Lo cerró @%d.", i.ClosedByTx)
	}
	t.open()
	if i.Agent != "" {
		t.line("Responsable: %s", t.inline(i.Agent, 80))
	}
	if i.CulpritMotive != "" {
		t.line("Motivo del culpable: %s", t.inline(i.CulpritMotive, 200))
	}
	if i.DismissedBy != "" {
		t.line("Lo descartó %s: %s", t.inline(i.DismissedBy, 80), t.inline(i.DismissReason, 200))
	}
	if i.Summary != "" {
		t.line("  %s", t.inline(i.Summary, 400))
	}
	if len(i.Tests) > 0 {
		t.line("Fallan: %s", t.inline(strings.Join(i.Tests, ", "), 600))
	}
	for _, n := range i.NoteList {
		t.line("Nota de @%s, %s:", t.inline(n.Author, 80), day(n.At))
		t.longMarkdown(n.Body, 0, 2000, noteID(n.At))
	}
	t.close()
	if i.NotesHidden {
		t.line("Las notas son de los miembros del proyecto.")
	}
	if i.NotePage < i.NotePages {
		t.line("Hay más notas: notes_page=%d.", i.NotePage+1)
	}
	if i.CulpritTx != 0 && i.Trunk == "" {
		t.line("where_is_change con change=%d dice en qué entornos y versiones está el culpable.", i.CulpritTx)
	}
	if i.Open {
		t.line("No se cierra a mano desde aquí: se cierra solo cuando vuelve el verde.")
	}
	if i.URL != "" {
		t.line("%s", i.URL)
	}
	return t.finish(), nil
}

type incidentPeriod struct {
	From                time.Time `json:"from"`
	Opened              int       `json:"opened"`
	Recovered           int       `json:"recovered"`
	Dismissed           int       `json:"dismissed"`
	RedSeconds          int64     `json:"red_seconds"`
	MeanRecoverySeconds int64     `json:"mean_recovery_seconds"`
}

func (p incidentPeriod) String() string {
	d := func(s int64) string { return (time.Duration(s) * time.Second).String() }
	out := fmt.Sprintf("abiertos %d, recuperados %d, en rojo %s", p.Opened, p.Recovered, d(p.RedSeconds))
	if p.Recovered > 0 {
		out += ", recuperación media " + d(p.MeanRecoverySeconds)
	}
	if p.Dismissed > 0 {
		out += fmt.Sprintf(", descartados %d", p.Dismissed)
	}
	return out
}

// incidentMetrics son solo números y fechas: no hay texto ajeno que marcar.
func (s *session) incidentMetrics(ctx context.Context, t *text, base string, in incidentsInput) (string, error) {
	q := url.Values{}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.Days != 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	if in.By != "" {
		q.Set("by", in.By)
	}
	var m struct {
		Enabled bool             `json:"enabled"`
		Days    int              `json:"days"`
		Total   incidentPeriod   `json:"total"`
		Periods []incidentPeriod `json:"periods"`
		OpenNow int              `json:"open_now"`
		Hidden  int              `json:"hidden"`
	}
	path := base + "/incidents/metrics"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := s.get(ctx, path, &m); err != nil {
		return "", err
	}
	if !m.Enabled {
		t.line("El verificador está apagado en este proyecto.")
		return t.finish(), nil
	}
	t.line("Últimos %d días: %s.", m.Days, m.Total.String())
	if m.OpenNow > 0 {
		t.line("Abiertos ahora: %d.", m.OpenNow)
	}
	for _, p := range m.Periods {
		t.line("%s: %s.", p.From.UTC().Format("2006-01-02"), p.String())
	}
	if m.Hidden > 0 {
		t.line("jig ya no guarda %d incidentes antiguos: esos periodos pueden estar incompletos.", m.Hidden)
	}
	return t.finish(), nil
}

func (s *session) updateIncident(ctx context.Context, in updateIncidentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.ID <= 0 {
		return "", errors.New("«id» es el número del incidente")
	}
	path := base + "/incidents/" + strconv.FormatInt(in.ID, 10)
	// onTrunk añade el tronco a la consulta de la escritura, con lo que ya lleve.
	onTrunk := func(p string, q url.Values) string {
		if in.Trunk != "" {
			q.Set("trunk", in.Trunk)
		}
		if len(q) > 0 {
			p += "?" + q.Encode()
		}
		return p
	}
	q := url.Values{}
	t := &text{}
	switch in.Action {
	case "claim":
		var out struct {
			Owner struct {
				Handle string `json:"handle"`
			} `json:"owner"`
			RelievedFrom string `json:"relieved_from"`
		}
		if in.Agent != "" {
			q.Set("agent", in.Agent)
		}
		if err := s.call(ctx, http.MethodPost, onTrunk(path+"/claim", q), nil, &out); err != nil {
			return "", err
		}
		t.line("El incidente #%d lo tiene @%s.", in.ID, out.Owner.Handle)
		if out.RelievedFrom != "" {
			t.line("Relevas a @%s, que llevaba un rato sin señales: lee sus notas antes de repetir lo que ya probó.", out.RelievedFrom)
		}
	case "release":
		if err := s.call(ctx, http.MethodDelete, onTrunk(path+"/claim", q), nil, nil); err != nil {
			return "", err
		}
		t.line("Incidente #%d suelto: puede tomarlo otro.", in.ID)
	case "note":
		if strings.TrimSpace(in.Body) == "" {
			return "", errors.New("con «note» va «body»")
		}
		if in.Agent != "" {
			q.Set("agent", in.Agent)
		}
		var out struct {
			InProjectNotes bool `json:"in_project_notes"`
		}
		if err := s.post(ctx, onTrunk(path+"/notes", q), map[string]any{"body": in.Body}, &out); err != nil {
			return "", err
		}
		t.line("Nota guardada en el incidente #%d.", in.ID)
		if out.InProjectNotes {
			t.line("Como el incidente está cerrado, queda también en las notas para agentes del proyecto.")
		}
	default:
		return "", errors.New("«action» es claim, release o note")
	}
	return t.finish(), nil
}
