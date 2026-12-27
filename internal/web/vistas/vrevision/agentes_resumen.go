package vrevision

import (
	"context"
	"jighub/internal/aparatos"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"strings"
)

func AgentUseText(ctx context.Context, x *aparatos.AgentSummary) string {
	used := textos.RevisionAgentesResumenSinUsar.T(ctx)
	if !x.LastUsed.IsZero() {
		used = textos.RevisionAgentesResumenUsado.T(ctx, idioma.Dia(ctx, x.LastUsed.Local()))
	}
	return used + " · " + textos.RevisionAgentesResumenCredenciales.T(ctx, x.Credentials)
}

func AgentTransferText(ctx context.Context, x *aparatos.AgentSummary) string {
	if x.TransferTo == "" {
		return ""
	}
	return textos.RevisionAgentesResumenTraspaso.T(ctx, "@"+x.TransferTo, idioma.Dia(ctx, x.TransferUntil.Local()))
}

// agentReachShown son cuántos sitios se nombran en la lista.
const agentReachShown = 4

func AgentReachText(ctx context.Context, x *aparatos.AgentSummary) string {
	all := append(append([]aparatos.Reach{}, x.Orgs...), x.Projects...)
	if len(all) == 0 {
		return ""
	}
	var names []string
	for _, a := range all[:min(len(all), agentReachShown)] {
		names = append(names, a.Name+" ("+strings.ToLower(a.Role.LabelIn(ctx))+")")
	}
	text := textos.RevisionAgentesResumenLlega.T(ctx, strings.Join(names, ", "))
	if n := len(all) - agentReachShown; n > 0 {
		text += textos.RevisionAgentesResumenSitiosMas.T(ctx, n)
	}
	return text
}

func AgentPendingText(ctx context.Context, x *aparatos.AgentSummary) string {
	var out []string
	add := func(n int, form idioma.Plural) {
		if n > 0 {
			out = append(out, form.T(ctx, n))
		}
	}
	add(x.Pending.Issues, textos.RevisionAgentesResumenIssues)
	add(x.Pending.Queue, textos.RevisionAgentesResumenCola)
	add(x.Pending.Proposals, textos.RevisionAgentesResumenPropuestas)
	add(x.Pending.Reviews, textos.RevisionAgentesResumenRevisiones)
	add(x.Pending.Questions, textos.RevisionAgentesResumenPreguntas)
	if len(out) == 0 {
		return ""
	}
	return textos.RevisionAgentesResumenPendiente.T(ctx, strings.Join(out, ", "))
}
