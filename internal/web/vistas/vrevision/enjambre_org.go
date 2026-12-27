package vrevision

import (
	"context"
	"jighub/internal/idioma"
	"jighub/internal/panorama"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// OrgSwarmVM es la pantalla.
type OrgSwarmVM struct {
	vbase.Page
	Org store.Organization
	R   panorama.Report
}

// orgSwarmCount dice «1 cosa» o «N cosas»; nada si es cero.
func orgSwarmCount(ctx context.Context, n int, p idioma.Plural) string {
	if n == 0 {
		return ""
	}
	return p.T(ctx, n)
}

func orgSwarmJoin(parts ...string) string {
	var out []string
	for _, x := range parts {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " · ")
}

func orgSwarmSummary(ctx context.Context, r panorama.Report) string {
	out := textos.RevisionUnionOrgSinProyectos.T(ctx)
	if n := len(r.Projects); n > 0 {
		need := r.Attention()
		switch {
		case need == 0:
			out = textos.RevisionUnionOrgNada.T(ctx, n)
		case need == 1:
			out = textos.RevisionUnionOrgUnoPide.T(ctx, idioma.Numero(ctx, n))
		default:
			out = textos.RevisionUnionOrgVariosPiden.T(ctx, idioma.Numero(ctx, need), idioma.Numero(ctx, n))
		}
	}
	if r.Others > 0 {
		out += " " + textos.RevisionUnionOrgAjenos.T(ctx, r.Others)
	}
	return out
}

// orgSwarmTrunk es la marca del tronco: color y texto.
func orgSwarmTrunkKind(p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return "peligro"
	case panorama.Green:
		return "ok"
	}
	return "neutro"
}

func orgSwarmTrunkText(ctx context.Context, p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return textos.RevisionUnionTroncoRojo.T(ctx)
	case panorama.Green:
		return textos.RevisionUnionTroncoVerde.T(ctx)
	case panorama.Unverified:
		return textos.RevisionUnionSinVerificar.T(ctx)
	}
	return textos.RevisionUnionSinDatosRec.T(ctx)
}

// orgSwarmOwner dice quién tiene el incidente abierto.
func orgSwarmOwner(ctx context.Context, p panorama.Project) string {
	switch {
	case p.Owner == "":
		return textos.RevisionUnionIncidenteSolo.T(ctx)
	case p.OwnerQuiet:
		return textos.RevisionUnionIncidenteCallado.T(ctx, p.Owner)
	}
	return textos.RevisionUnionIncidenteDe.T(ctx, p.Owner)
}

// orgSwarmWaiting es lo que espera a una persona; vacío si nada.
func orgSwarmWaiting(ctx context.Context, p panorama.Project) string {
	questions := orgSwarmCount(ctx, p.Questions, textos.RevisionUnionPreguntas)
	if p.Blocked > 0 {
		questions += " (" + orgSwarmCount(ctx, p.Blocked, textos.RevisionUnionConAgenteParado) + ")"
	}
	out := orgSwarmJoin(questions,
		orgSwarmCount(ctx, p.Approvals, textos.RevisionUnionAprobacionesN),
		orgSwarmCount(ctx, p.Held, textos.RevisionUnionRetenidos),
		orgSwarmCount(ctx, p.Deployments, textos.RevisionUnionDespliegues),
		orgSwarmCount(ctx, p.Budgets, textos.RevisionUnionPresupuestosN),
		orgSwarmCount(ctx, p.Scripts, textos.RevisionUnionTareasAprobar),
		orgSwarmCount(ctx, p.Posts, textos.RevisionUnionAportaciones),
		orgSwarmCount(ctx, p.Exhausted, textos.RevisionUnionColaSinIntentos),
		orgSwarmCount(ctx, p.Changed, textos.RevisionUnionColaReponer))
	if out == "" {
		return ""
	}
	return textos.RevisionUnionEsperaPersona.T(ctx, out)
}

// orgSwarmWorking es lo que está en marcha: agentes, atascos, cola y gasto declarado.
func orgSwarmWorking(ctx context.Context, p panorama.Project) string {
	var said, halted, queue, paused, spend string
	if p.SaysStuck > 0 {
		said = textos.RevisionUnionDicenAtascados.T(ctx, strings.Join(p.StuckAgents, ", "))
		if p.SaysStuck > len(p.StuckAgents) {
			said = textos.RevisionUnionYMas.T(ctx, said, idioma.Numero(ctx, p.SaysStuck-len(p.StuckAgents)))
		}
	}
	if p.Halted {
		halted = textos.RevisionUnionEnjambreParado.T(ctx)
	}
	if p.Taken+p.Free > 0 {
		queue = textos.RevisionUnionColaEstado.T(ctx, textos.RevisionUnionTomadas.T(ctx, p.Taken), idioma.Numero(ctx, p.Free))
	}
	if p.Paused {
		paused = textos.RevisionUnionRepartoPausado.T(ctx)
	}
	if p.TokensWeek > 0 {
		spend = textos.RevisionUnionGastoOrg.T(ctx, textos.RevisionUnionCifra(ctx, p.TokensToday, presupuesto.Count(p.TokensToday)),
			textos.RevisionUnionCifra(ctx, p.TokensWeek, presupuesto.Count(p.TokensWeek)))
	}
	out := orgSwarmJoin(halted,
		orgSwarmCount(ctx, p.Agents, textos.RevisionUnionAgentesTrab),
		orgSwarmCount(ctx, p.Idle, textos.RevisionUnionSinLatido),
		said, queue, paused, spend)
	if out == "" {
		return textos.RevisionUnionSinActividad.T(ctx)
	}
	return out
}
