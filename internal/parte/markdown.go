package parte

// El parte en Markdown, para bajarlo. Fuera de las marcas solo va lo que escribe jighub (encabezados, cuentas y nombres de
// proyecto, que jighub valida); todo lo demás, también los nombres de los agentes, va en un bloque de código entre marcas con un
// sello al azar, así que no puede ni darse formato ni hacerse pasar por jighub.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issues"
	"jighub/internal/textos"
)

// Document es un informe en Markdown que se va escribiendo.
type Document struct {
	b          strings.Builder
	seal       string
	begin, end string // las marcas, en el idioma del informe
}

// NewDocument empieza un informe con su título y el aviso de las marcas.
func NewDocument(ctx context.Context, title string, per Period, now time.Time) *Document {
	var b [8]byte
	_, _ = rand.Read(b[:])
	d := &Document{seal: hex.EncodeToString(b[:]), begin: textos.EnjambreParteAjenoInicio.T(ctx), end: textos.EnjambreParteAjenoFin.T(ctx)}
	d.Line("# %s\n", title)
	d.Line("%s\n", textos.EnjambreParteHasta.T(ctx, per.Sentence(ctx), Stamp(per.Until)))
	d.Line("%s\n", textos.EnjambreParteInformeGenerado.T(ctx, Stamp(now), d.seal, d.seal))
	return d
}

// Line escribe una línea de jighub. Sus argumentos no llevan texto ajeno.
func (d *Document) Line(format string, args ...any) {
	fmt.Fprintf(&d.b, format+"\n", args...)
}

// Foreign escribe líneas con texto ajeno: cada una queda en una sola línea, dentro de un bloque de código más largo que
// cualquier valla que traigan y entre las marcas.
func (d *Document) Foreign(lines []string) {
	clean := make([]string, len(lines))
	for i, l := range lines {
		s, _ := issues.VisibleLine(l) // sin recortar: cada parte ya viene recortada y la dirección va al final
		clean[i] = strings.Join(strings.Fields(s), " ")
	}
	body := strings.Join(clean, "\n")
	fence := codeFence(body)
	d.Line("%s %s\n\n%stext\n%s\n%s\n\n%s %s\n", d.begin, d.seal, fence, body, fence, d.end, d.seal)
}

// Section escribe un encabezado con cuántas cosas lleva y las cosas como texto ajeno; sin ninguna no escribe nada.
func (d *Document) Section(level int, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	d.Line("%s %s (%d)\n", strings.Repeat("#", level), title, len(lines))
	d.Foreign(lines)
}

// String es el informe.
func (d *Document) String() string { return d.b.String() }

// codeFence es una valla de código más larga que cualquiera que traiga el texto.
func codeFence(s string) string {
	run, longest := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

// Join une las partes que no están vacías.
func Join(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func change(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }

func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return Stamp(t)
}

// Markdown es el parte para bajarlo. title dice de qué es y base, la dirección del sitio sin barra final.
func (r Report) Markdown(ctx context.Context, title, base string, now time.Time) string {
	d := NewDocument(ctx, title, r.Period, now)
	pending := func(items []Pending) []string {
		var out []string
		for _, i := range items {
			since, url := "", ""
			if !i.Since.IsZero() {
				since = textos.EnjambreParteDesde.T(ctx, Stamp(i.Since))
			}
			if i.Path != "" {
				url = base + i.Path
			}
			out = append(out, "- "+Join(Label(ctx, i.Kind), i.Project, i.Agent, since, i.Title, url))
		}
		return out
	}
	d.Section(2, textos.EnjambreParteEsperaPersona.T(ctx), pending(r.Needs))
	d.Section(2, textos.EnjambreParteAtascadoAhora.T(ctx), pending(r.Stuck))
	for _, p := range r.Projects {
		p.markdown(ctx, d, base)
	}
	if len(r.Needs)+len(r.Stuck)+len(r.Projects) == 0 {
		d.Line("%s\n", textos.EnjambreParteNadaEnPeriodo.T(ctx))
	}
	if len(r.Quiet) > 0 {
		d.Line("%s\n", textos.EnjambreParteSinNovedades.T(ctx, strings.Join(r.Quiet, ", ")))
	}
	if r.Omitted > 0 {
		d.Line("%s\n", textos.EnjambreParteProyectosSinMirar.T(ctx, r.Omitted))
	}
	return d.String()
}

func (p Project) markdown(ctx context.Context, d *Document, base string) {
	d.Line("## %s\n", p.Name)
	d.Line("%s %s%s\n", textos.EnjambreParteEntraronReversiones.T(ctx, p.Lands, p.Reverts), base, p.Path+"/enjambre")
	if len(p.Missing) > 0 {
		d.Line("%s\n", textos.EnjambreParteNoSePudoLeer.T(ctx, strings.Join(p.Missing, ", ")))
	}
	d.Section(3, textos.EnjambrePartePreguntasVencidas.T(ctx), questionLines(ctx, p.Expired))

	d.Section(3, textos.EnjambreParteTroncoRojo.T(ctx), redLines(ctx, p.Red))
	d.Section(3, textos.EnjambreParteRevertidos.T(ctx), revertLines(ctx, p.Reverted))
	d.Section(3, textos.EnjambreParteNoPudieronEntrar.T(ctx), clashLines(ctx, p.Clashes))
	if !p.ClashesSince.IsZero() {
		d.Line("%s\n", textos.EnjambreParteChoquesDesde.T(ctx, Stamp(p.ClashesSince)))
	}
	d.Section(3, textos.EnjambreParteTareasNoSalieron.T(ctx), attemptLines(ctx, p.Failed))
	d.Section(3, textos.EnjambreParteTareasTerminadas.T(ctx), doneLines(p.Done))
	d.Section(3, textos.EnjambreParteEntraron.T(ctx), changeLines(p.Landed))
	if more := p.Lands - len(p.Landed); more > 0 {
		d.Line("%s\n", textos.EnjambreParteNoSeListan.T(ctx, more))
	}

	d.Section(3, textos.EnjambrePartePruebasTareas.T(ctx), runLines(p.Verify.VerifySentence(ctx), p.Tasks.TaskSentence(ctx)))
	d.Section(3, textos.EnjambreParteDespliegues.T(ctx), deployLines(ctx, p.Deploys))

	var lines []string
	for _, x := range p.Spend {
		lines = append(lines, "- "+Join(x.Agent, strconv.FormatInt(x.Tokens, 10)+" tokens"))
	}
	d.Section(3, textos.EnjambreParteGasto.T(ctx), lines)

	if p.Forecast != nil {
		var ahead []string
		for _, l := range p.Forecast.Lines() {
			ahead = append(ahead, "- "+l)
		}
		d.Section(3, textos.EnjambreParteCuantoQueda.T(ctx), ahead)
		d.Line("%s\n", p.Forecast.Note)
	}
}

func momentLines(items []Moment) []string {
	var out []string
	for _, x := range items {
		out = append(out, "- "+Join(Stamp(x.At), x.Project, x.Text))
	}
	return out
}

func redLines(ctx context.Context, items []Red) []string {
	var lines []string
	for _, x := range items {
		state := textos.EnjambreParteCerrado.T(ctx)
		switch {
		case x.Open:
			state = textos.EnjambreParteSigueRojo.T(ctx)
		case x.Dismissed != "":
			state = textos.EnjambreParteDescartado.T(ctx, x.Dismissed)
		case !x.Closed.IsZero():
			state = textos.EnjambreParteRecuperadoEl.T(ctx, Stamp(x.Closed))
			if d := x.Lasted(); d != "" {
				state += textos.EnjambreParteEnRojoEntre.T(ctx, d)
			}
		}
		reverted := ""
		if x.RevertedByTx != 0 {
			reverted = textos.EnjambreParteRevirtioCon.T(ctx, change(x.RevertedByTx))
		}
		lines = append(lines, "- "+Join(textos.EnjambreParteDesde.T(ctx, Stamp(x.Opened)), state, x.Agent, x.Summary, reverted, x.Who(ctx), x.LastNote(ctx)))
	}
	return lines
}

func questionLines(ctx context.Context, items []Question) []string {
	var out []string
	for _, q := range items {
		stopped, state := "", textos.EnjambreParteVencioEl.T(ctx, Stamp(q.At))
		if q.Blocked {
			stopped = textos.EnjambreParteParadoPorElla.T(ctx)
		}
		if q.Waiting {
			state = textos.EnjambreParteEsperaRespuesta.T(ctx, Stamp(q.At))
		}
		out = append(out, "- "+Join(q.Agent, state, q.Text, stopped, q.ProceededNote(ctx)))
	}
	return out
}

func revertLines(ctx context.Context, items []Revert) []string {
	var out []string
	for _, x := range items {
		undone, tests := change(x.Tx), ""
		if x.OfTx != 0 {
			undone = textos.EnjambreParteDeshizo.T(ctx, undone, change(x.OfTx))
		}
		if len(x.Tests) > 0 {
			tests = textos.EnjambreParteFallaban.T(ctx, strings.Join(x.Tests, ", "))
		}
		out = append(out, "- "+Join(undone, x.Agent, x.Motive, textos.EnjambrePartePorQue.T(ctx, x.Why), tests))
	}
	return out
}

func clashLines(ctx context.Context, items []Clash) []string {
	var out []string
	for _, x := range items {
		out = append(out, "- "+Join(ClashLabel(ctx, x.Outcome), x.Agent, when(x.At), x.Task))
	}
	return out
}

func attemptLines(ctx context.Context, items []Attempt) []string {
	var out []string
	for _, x := range items {
		tried, why := "", ""
		if x.Tried != "" {
			tried = textos.EnjambreParteProbo.T(ctx, x.Tried)
		}
		if x.Why != "" {
			why = textos.EnjambrePartePorQue.T(ctx, textos.AvisoGuardado(ctx, "cola-agentes", x.Why))
		}
		out = append(out, "- "+Join("#"+strconv.Itoa(x.Number)+" "+x.Title, x.Agent, x.Outcome, tried, why))
	}
	return out
}

func doneLines(items []Done) []string {
	var out []string
	for _, x := range items {
		out = append(out, "- "+Join("#"+strconv.Itoa(x.Number)+" "+x.Title, x.Agent, when(x.At)))
	}
	return out
}

func changeLines(items []Change) []string {
	var out []string
	for _, x := range items {
		out = append(out, "- "+Join(change(x.Tx), x.Agent, when(x.At), x.Motive))
	}
	return out
}

// Markdown es el informe del agente para bajarlo.
func (r AgentReport) Markdown(ctx context.Context, base string, now time.Time) string {
	d := NewDocument(ctx, textos.EnjambreParteInformeAgente.T(ctx, r.Agent), r.Period, now)
	var cuts []string
	for _, c := range r.Cuts {
		cuts = append(cuts, "- "+c.Sentence(ctx)+" "+base+c.Path)
	}
	d.Section(2, textos.EnjambreParteCortacircuitos.T(ctx), cuts)
	d.Section(2, textos.EnjambreParteFrenosPuestos.T(ctx), r.Brakes)
	d.Section(2, textos.EnjambreParteLineaDeTiempo.T(ctx), momentLines(r.Timeline))
	if r.TimelineOmitted > 0 {
		d.Line("%s\n", textos.EnjambreParteRenglonesOmitidos.T(ctx, r.TimelineOmitted))
	}
	if len(r.TimelineNotes) > 0 {
		d.Line("%s\n", textos.EnjambreParteLineaNoPuede.T(ctx))
		for _, n := range r.TimelineNotes {
			d.Line("- %s", n)
		}
		d.Line("")
	}
	for _, p := range r.Projects {
		d.Line("## %s\n", p.Name)
		d.Line("%s %s%s\n", textos.EnjambreParteCuentasAgente.T(ctx, p.Lands, len(p.Reverted), p.Half()), base, p.Path)
		if len(p.Missing) > 0 {
			d.Line("%s\n", textos.EnjambreParteNoSePudoLeer.T(ctx, strings.Join(p.Missing, ", ")))
		}
		d.Section(3, textos.EnjambreParteEntro1.T(ctx), changeLines(p.Landed))
		if more := p.Lands - len(p.Landed); more > 0 {
			d.Line("%s\n", textos.EnjambreParteNoSeListan.T(ctx, more))
		}
		d.Section(3, textos.EnjambreParteLeRevirtieron.T(ctx), revertLines(ctx, p.Reverted))
		d.Section(3, textos.EnjambreParteRojoPorSuyos.T(ctx), redLines(ctx, p.Red))

		var lines []string
		for _, x := range p.Folders {
			lines = append(lines, "- "+Join(x.Name, x.Task, textos.EnjambreParteArchivosSinEntrar.T(ctx, x.Drafts), when(x.Since)))
		}
		d.Section(3, textos.EnjambreParteAMediasCarpetas.T(ctx), lines)
		lines = nil
		for _, x := range p.Holding {
			lines = append(lines, "- "+Join("#"+strconv.Itoa(x.Number)+" "+x.Title, textos.EnjambreParteVenceEl.T(ctx, Stamp(x.ExpiresAt))))
		}
		d.Section(3, textos.EnjambreParteAMediasTareas.T(ctx), lines)
		lines = nil
		for _, x := range p.Held {
			lines = append(lines, "- "+Join(x.Ref, x.State, x.Title, when(x.Since)))
		}
		d.Section(3, textos.EnjambreParteAMediasEsperan.T(ctx), lines)
		d.Section(3, textos.EnjambreParteAMediasPreguntas.T(ctx), questionLines(ctx, p.Questions))
		lines = nil
		for _, x := range p.Proposals {
			lines = append(lines, "- #"+strconv.Itoa(x.Number)+" "+x.Title)
		}
		d.Section(3, textos.EnjambreParteAMediasPropuestas.T(ctx), lines)
		lines = nil
		for _, x := range p.Runs {
			lines = append(lines, "- "+Join(x.Task, x.State, when(x.Since)))
		}
		d.Section(3, textos.EnjambreParteAMediasEjecuciones.T(ctx), lines)
		lines = nil
		for _, x := range p.Notes {
			lines = append(lines, "- "+Join(x.Path, x.Text))
		}
		d.Section(3, textos.EnjambreParteNotasSiguen.T(ctx), lines)
		lines = nil
		for _, x := range p.Intents {
			lines = append(lines, "- "+Join(x.Path, x.Note, textos.EnjambreParteVenceEl.T(ctx, Stamp(x.ExpiresAt))))
		}
		d.Section(3, textos.EnjambreParteAvisosIntencion.T(ctx), lines)
		d.Section(3, textos.EnjambreParteAMediasNoSalieron.T(ctx), attemptLines(ctx, p.Failed))
		d.Section(3, textos.EnjambreParteAMediasIntentos.T(ctx), clashLines(ctx, p.Clashes))
		d.Section(3, textos.EnjambreParteTareasTerminadas.T(ctx), doneLines(p.Done))
		d.Section(3, textos.EnjambreParteTareasASuNombre.T(ctx), runLines(p.Tasks.TaskSentence(ctx)))
		d.Section(3, textos.EnjambreParteDesplieguesPidio.T(ctx), deployLines(ctx, p.Deploys))
		if p.Tokens > 0 {
			d.Line("%s\n", textos.EnjambreParteGastoTokens.T(ctx, p.Tokens))
		}
	}
	if len(r.Projects) == 0 {
		d.Line("%s\n", textos.EnjambreParteNadaQueContarYa.T(ctx))
	}
	if r.Omitted > 0 {
		d.Line("%s\n", textos.EnjambreParteProyectosSinMirar.T(ctx, r.Omitted))
	}
	return d.String()
}
