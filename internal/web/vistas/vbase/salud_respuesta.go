package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
	"net/url"
	"strconv"
)

// responseRow es una cifra de este periodo y la del anterior.
type responseRow struct {
	Label, Current, Previous string
}

func responseRows(ctx context.Context, h community.ResponseHealth) []responseRow {
	n := strconv.Itoa
	by := func(b community.ResponseBy) string {
		if b.Count == 0 {
			return "0"
		}
		return textos.OrgEConMediana.T(ctx, n(b.Count), community.WaitTextIn(ctx, b.MedianSeconds))
	}
	kind := func(c *community.ResponseCounts) string {
		if c == nil {
			return textos.OrgEApagado.T(ctx)
		}
		return textos.OrgEAbiertosSinResponder.T(ctx, n(c.Opened), n(c.Unanswered), community.WaitTextIn(ctx, c.First.MedianSeconds))
	}
	back := func(all, returned int) string { return textos.OrgEVolvieron.T(ctx, n(all), n(returned)) }
	row := func(label string, get func(community.ResponsePeriod) string) responseRow {
		return responseRow{Label: label, Current: get(h.Current), Previous: get(h.Previous)}
	}
	return []responseRow{
		row(textos.OrgEAbiertos.T(ctx), func(p community.ResponsePeriod) string { return n(p.Total.Opened) }),
		row(textos.OrgESinResponder.T(ctx), func(p community.ResponsePeriod) string { return n(p.Total.Unanswered) }),
		row(textos.OrgEMedianaPrimera.T(ctx), func(p community.ResponsePeriod) string { return community.WaitTextIn(ctx, p.Total.First.MedianSeconds) }),
		row(textos.OrgEPrimeroPersona.T(ctx), func(p community.ResponsePeriod) string { return by(p.Total.ByPerson) }),
		row(textos.OrgEPrimeroAgente.T(ctx), func(p community.ResponsePeriod) string { return by(p.Total.ByAgent) }),
		row(textos.OrgESoloAgentes.T(ctx), func(p community.ResponsePeriod) string { return n(p.Total.AgentsOnly) }),
		row(textos.OrgEIssues.T(ctx), func(p community.ResponsePeriod) string { return kind(p.Issues) }),
		row(textos.OrgEDiscusiones.T(ctx), func(p community.ResponsePeriod) string { return kind(p.Discussions) }),
		row(textos.OrgEPropuestas.T(ctx), func(p community.ResponsePeriod) string { return kind(p.Proposals) }),
		row(textos.OrgEPreguntasResueltas.T(ctx), func(p community.ResponsePeriod) string {
			return textos.OrgENDeM.T(ctx, n(p.Questions.Resolved), n(p.Questions.Asked))
		}),
		row(textos.OrgEAceptadasPersona.T(ctx), func(p community.ResponsePeriod) string { return n(p.Questions.ByPerson) }),
		row(textos.OrgEAceptadasAgente.T(ctx), func(p community.ResponsePeriod) string { return n(p.Questions.ByAgent) }),
		row(textos.OrgEPersonasNuevas.T(ctx), func(p community.ResponsePeriod) string { return back(p.Newcomers.People, p.Newcomers.PeopleReturned) }),
		row(textos.OrgEAgentesNuevos.T(ctx), func(p community.ResponsePeriod) string { return back(p.Newcomers.Agents, p.Newcomers.AgentsReturned) }),
	}
}

// responseHref es la dirección de la descarga con el mismo periodo que se está mirando.
func responseHref(path string, days int, since, until, format string) string {
	q := url.Values{"formato": {format}}
	if days > 0 {
		q.Set("dias", strconv.Itoa(days))
	}
	if since != "" {
		q.Set("desde", since)
	}
	if until != "" {
		q.Set("hasta", until)
	}
	return path + "?" + q.Encode()
}
