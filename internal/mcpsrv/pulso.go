package mcpsrv

// El pulso de un proyecto: quién contribuye (GET …/contributors) y el resumen de un periodo (GET …/pulse), con sus permisos.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type contributorsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    *int   `json:"days,omitempty" jsonschema:"los últimos tantos días (90 si no se dice); 0: desde siempre"`
	textInput
}

func registerPulse(srv *mcp.Server, s *session) {
	add(srv, "project_contributors", "Quién contribuye", "Quién ha ayudado en un proyecto y quién responde por cada agente.", true, s.projectContributors)
	add(srv, "project_pulse", "Resumen de un periodo", "Qué pasó en un proyecto en un periodo: qué entró y quedó en verde, issues y discusiones abiertas y cerradas, versiones publicadas y quién ayuda por primera vez.", true, s.projectPulse)
	add(srv, "org_pulse", "Resumen de una organización", "Qué se movió en un periodo entre los proyectos de una organización que puedes ver: cifras totales, por proyecto y versiones publicadas. El detalle de cada uno, con project_pulse.", true, s.orgPulse)
	add(srv, "org_community_health", "Salud de comunidad de una organización", "Qué les falta a los proyectos de una organización que mantienes (código de conducta, guía, licencia, plantillas…) y qué se arregla una sola vez en el proyecto «perfil». El detalle de cada uno, con community_health.", true, s.orgCommunityHealth)
	add(srv, "org_awaiting_reply", "Lo que espera respuesta en una organización", "Para quien mantiene: lo que espera respuesta en los proyectos de la organización que mantienes, junto, lo que más lleva primero. De un solo proyecto, awaiting_reply.", true, s.orgAwaitingReply)
	add(srv, "project_maintainers", "A quién preguntar", "Quién mantiene cada parte de un proyecto: las reglas de CODEOWNERS con sus responsables y, si eres del proyecto, sus mantenedores. Para una sola ruta usa path_owners.", true, s.projectMaintainers)
}

type areasInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func (s *session) projectMaintainers(ctx context.Context, in areasInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Codeowners bool   `json:"has_codeowners"`
		Unread     string `json:"unread_reason"`
		Truncated  bool   `json:"truncated"`
		Areas      []struct {
			Pattern string `json:"pattern"`
			Owners  []struct {
				User string `json:"user"`
			} `json:"owners"`
		} `json:"areas"`
		Maintainers []struct {
			Handle string `json:"handle"`
		} `json:"maintainers"`
	}
	if err := s.get(ctx, base+"/maintainers", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case d.Unread != "":
		t.line("CODEOWNERS no se leyó entero: %s", t.inline(d.Unread, 200))
	case len(d.Areas) == 0:
		t.line("El proyecto no reparte sus partes en CODEOWNERS.")
	default:
		t.line("Por partes (de las que alcanzan una ruta, manda la de más abajo):")
		t.open()
		for _, a := range d.Areas {
			names := make([]string, len(a.Owners))
			for i, o := range a.Owners {
				names[i] = "@" + o.User
			}
			who := strings.Join(names, ", ")
			if who == "" {
				who = "sin responsable"
			}
			t.line("- %s: %s", t.inline(a.Pattern, 200), t.inline(who, 300))
		}
		t.close()
		if d.Truncated {
			t.line("Hay más reglas en CODEOWNERS.")
		}
	}
	if len(d.Maintainers) > 0 {
		names := make([]string, len(d.Maintainers))
		for i, m := range d.Maintainers {
			names[i] = "@" + m.Handle
		}
		t.line("Mantienen el proyecto: %s", t.inline(strings.Join(names, ", "), 600))
	}
	return t.finish(), nil
}

type pulseInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"los últimos tantos días, de 1 a 366 (7 si no se dice)"`
	Since   string `json:"since,omitempty" jsonschema:"fecha AAAA-MM-DD (UTC), incluida; en vez de days"`
	Until   string `json:"until,omitempty" jsonschema:"fecha AAAA-MM-DD (UTC), incluida; con since (sin ella, hoy)"`
	textInput
}

type pulseList struct {
	Total int `json:"total"`
	Items []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Reason string `json:"reason"`
	} `json:"items"`
}

func (t *text) pulseItems(title string, l *pulseList) {
	if l == nil || l.Total == 0 {
		return
	}
	t.line("%s: %d", title, l.Total)
	t.open()
	for _, it := range l.Items {
		t.line("- #%d %s %s", it.Number, t.inline(it.Title, 200), t.inline(it.Reason, 20))
	}
	t.close()
}

func (s *session) projectPulse(ctx context.Context, in pulseInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Days != 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	if in.Since != "" {
		q.Set("since", in.Since)
	}
	if in.Until != "" {
		q.Set("until", in.Until)
	}
	var d struct {
		From     time.Time `json:"from"`
		To       time.Time `json:"to"`
		Landed   int       `json:"landed"`
		Verified int       `json:"verified"`
		Pending  int       `json:"pending"`
		Reverted int       `json:"reverted"`
		Changes  []struct {
			Tx     int64  `json:"tx"`
			Motive string `json:"motive"`
		} `json:"verified_changes"`
		IssuesOpened      *pulseList `json:"issues_opened"`
		IssuesClosed      *pulseList `json:"issues_closed"`
		DiscussionsOpened *pulseList `json:"discussions_opened"`
		DiscussionsClosed *pulseList `json:"discussions_closed"`
		Releases          []struct {
			Tag   string `json:"tag"`
			Tx    int64  `json:"tx"`
			Trunk string `json:"trunk"`
		} `json:"releases"`
		Newcomers []contributorData  `json:"newcomers"`
		Responses responseHealthData `json:"response_health"`
	}
	if err := s.get(ctx, base+"/pulse?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Del %s al %s (UTC).", d.From.Format(time.DateOnly), d.To.Add(-time.Second).Format(time.DateOnly))
	t.line("Entraron %d cambios: %d en verde, %d sin probar y %d revertidos.", d.Landed, d.Verified, d.Pending, d.Reverted)
	t.responseHealth(d.Responses)
	if len(d.Changes) > 0 {
		t.line("En verde:")
		t.open()
		for _, c := range d.Changes {
			t.line("- @%d %s", c.Tx, t.inline(c.Motive, 200))
		}
		t.close()
	}
	if len(d.Releases) > 0 {
		t.line("Versiones publicadas:")
		t.open()
		for _, r := range d.Releases {
			t.line("- %s (%s)", t.inline(r.Tag, 80), versionAt(r.Trunk, uint64(max(r.Tx, 0))))
		}
		t.close()
	}
	t.pulseItems("Issues abiertos", d.IssuesOpened)
	t.pulseItems("Issues cerrados", d.IssuesClosed)
	t.pulseItems("Discusiones abiertas", d.DiscussionsOpened)
	t.pulseItems("Discusiones cerradas", d.DiscussionsClosed)
	t.contributors("Ayudan por primera vez:", d.Newcomers)
	return t.finish(), nil
}

type contributorData struct {
	Handle            string   `json:"handle"`
	Responsible       string   `json:"responsible"`
	ResponsibleKind   string   `json:"responsible_kind"`
	ResponsibleHidden bool     `json:"responsible_hidden"`
	Does              []string `json:"does"`
	Recognized        []string `json:"recognized"`
	New               bool     `json:"new"`
}

func (t *text) contributors(title string, list []contributorData) {
	if len(list) == 0 {
		return
	}
	t.line("%s", title)
	t.open()
	for _, c := range list {
		who := t.inline(c.Handle, 80)
		switch {
		case c.ResponsibleHidden && c.ResponsibleKind == "org":
			who += " (de una organización privada)"
		case c.ResponsibleHidden:
			who += " (de una persona que no publica su perfil)"
		case c.Responsible != "":
			who += " (de " + t.inline(c.Responsible, 80) + ")"
		}
		first := ""
		if c.New {
			first = "; primera vez"
		}
		did := c.Does
		if len(c.Recognized) > 0 {
			did = append(append([]string{}, did...), "reconocido a mano: "+strings.Join(c.Recognized, ", "))
		}
		t.line("- %s: %s%s", who, t.inline(strings.Join(did, ", "), 300), first)
	}
	t.close()
}

func (s *session) projectContributors(ctx context.Context, in contributorsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Days != nil {
		q.Set("days", strconv.Itoa(*in.Days))
	}
	var d struct {
		Days      int               `json:"days"`
		People    []contributorData `json:"people"`
		Agents    []contributorData `json:"agents"`
		Unnamed   int               `json:"unnamed"`
		Unlinked  bool              `json:"unlinked_changes"`
		Truncated bool              `json:"truncated"`
	}
	if err := s.get(ctx, base+"/contributors?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Days == 0 {
		t.line("Quién contribuye, desde siempre.")
	} else {
		t.line("Quién contribuye, últimos %d días.", d.Days)
	}
	t.contributors("Personas:", d.People)
	t.contributors("Agentes:", d.Agents)
	if len(d.People) == 0 && len(d.Agents) == 0 && d.Unnamed == 0 {
		t.line("Nadie en ese periodo.")
	}
	if d.Unnamed > 0 {
		t.line("Cuentas que no publican su perfil: %d.", d.Unnamed)
	}
	if d.Unlinked {
		t.line("Hay cambios sin cuenta vinculada: quien los hizo no sale.")
	}
	if d.Truncated {
		t.line("Hay más cuentas de las que se enseñan.")
	}
	return t.finish(), nil
}
