package mcpsrv

// El resumen de una organización (GET /api/v1/orgs/{org}/pulse), con sus permisos.

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

type orgPulseInput struct {
	Org   string `json:"org" jsonschema:"organización (nombre corto)"`
	Days  int    `json:"days,omitempty" jsonschema:"los últimos tantos días, de 1 a 366 (7 si no se dice)"`
	Since string `json:"since,omitempty" jsonschema:"fecha AAAA-MM-DD (UTC), incluida; en vez de days"`
	Until string `json:"until,omitempty" jsonschema:"fecha AAAA-MM-DD (UTC), incluida; con since (sin ella, hoy)"`
	textInput
}

func (s *session) orgPulse(ctx context.Context, in orgPulseInput) (string, error) {
	base, err := orgPath(in.Org)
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
	type counts struct {
		Landed            int `json:"landed"`
		Verified          int `json:"verified"`
		Pending           int `json:"pending"`
		Reverted          int `json:"reverted"`
		IssuesOpened      int `json:"issues_opened"`
		IssuesClosed      int `json:"issues_closed"`
		DiscussionsOpened int `json:"discussions_opened"`
		DiscussionsClosed int `json:"discussions_closed"`
		Releases          int `json:"releases"`
	}
	var d struct {
		From     time.Time `json:"from"`
		To       time.Time `json:"to"`
		Totals   counts    `json:"totals"`
		Visible  int       `json:"visible"`
		Active   int       `json:"active"`
		Projects []struct {
			Project string `json:"project"`
			Counts  counts `json:"counts"`
		} `json:"projects"`
		Releases []struct {
			Project string `json:"project"`
			Tag     string `json:"tag"`
		} `json:"releases"`
		Responses responseHealthData `json:"response_health"`
	}
	if err := s.get(ctx, base+"/pulse?"+q.Encode(), &d); err != nil {
		return "", err
	}
	line := func(c counts) []any {
		return []any{c.Verified, c.Pending, c.Reverted, c.IssuesOpened, c.IssuesClosed, c.DiscussionsOpened, c.DiscussionsClosed, c.Releases}
	}
	const shape = "%d en verde, %d sin probar, %d revertidos; issues %d abiertos y %d cerrados; discusiones %d abiertas y %d cerradas; %d versiones"
	t := newText(ctx, in.textInput)
	t.line("Del %s al %s (UTC).", d.From.Format(time.DateOnly), d.To.Add(-time.Second).Format(time.DateOnly))
	t.line("Se movieron %d de %d proyectos que puedes ver.", d.Active, d.Visible)
	t.line("En total, "+shape+".", line(d.Totals)...)
	t.responseHealth(d.Responses)
	if len(d.Projects) > 0 {
		t.open()
		for _, p := range d.Projects {
			t.line("- %s: "+shape, append([]any{t.inline(p.Project, 200)}, line(p.Counts)...)...)
		}
		t.close()
	}
	if len(d.Releases) > 0 {
		t.line("Versiones publicadas:")
		t.open()
		for _, r := range d.Releases {
			t.line("- %s %s", t.inline(r.Project, 200), t.inline(r.Tag, 80))
		}
		t.close()
	}
	return t.finish(), nil
}
