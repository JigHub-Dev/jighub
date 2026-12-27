// Package incidentes arma el informe en Markdown de un incidente del verificador. Lo usan la web y la API, que ya
// comprobaron quién puede leerlo; las notas de postmortem solo van si quien lo pide es miembro. Todo lo que escribió otra
// persona, un agente o la salida de las pruebas va entre marcas y en un bloque de código: no dibuja enlaces ni títulos.
package incidentes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/enclaro"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Razon dice en una frase por qué jig abrió el incidente (los mismos textos que da `jig verify`).
func Razon(r string) string { return enclaro.RazonDeIncidente(r) }

const (
	maxNotas       = 200
	maxSospechosos = 20
)

// Nota es una nota de postmortem.
type Nota struct {
	Autor, Texto string
	Cuando       time.Time
}

// Cambio es lo que jighub sabe de un sospechoso.
type Cambio struct{ Agente, Motivo string }

// Datos es un incidente con todo lo que va en su informe.
type Datos struct {
	Proyecto string // organización/proyecto
	Tronco   string // vacío: principal
	ID       int64
	// Gone: jig ya no guarda el incidente y solo quedan las notas de jighub.
	Gone, Abierto bool
	Incidente     jigd.Incident
	Cerrado       time.Time
	CerradoPor    uint64
	Descarte      *jigd.Dismissal
	Reversion     *jigd.Revert
	Sospechosos   map[uint64]Cambio
	Dueno         string
	Miembro       bool
	Notas         []Nota
	NotasTotal    int
}

// Reunir junta lo de jig (v) con lo de jighub. found es false si no existe: jig no lo guarda y no hay notas que leer. El
// tronco es el de ctx (jigd.WithTrunk), y v tiene que haberse leído con el mismo.
func Reunir(ctx context.Context, q store.Querier, p store.Project, proyecto string, v jigd.VerifyFull, id int64, miembro bool) (Datos, bool, error) {
	trunk := jigd.TrunkOf(ctx)
	d := Datos{Proyecto: proyecto, Tronco: trunk, ID: id, Gone: true, Miembro: miembro, Sospechosos: map[uint64]Cambio{}}
	if in := v.Incident; in != nil && in.ID == id {
		d.Gone, d.Abierto, d.Incidente = false, true, *in
	}
	var revertTx *uint64
	for _, h := range v.History {
		if h.ID != id || d.Abierto {
			continue
		}
		d.Gone, d.Incidente, d.Descarte, revertTx = false, h.Incident, h.Dismissed, h.RevertTx
		if h.ClosedMs > 0 && h.ClosedMs >= h.OpenedMs {
			d.Cerrado = time.UnixMilli(h.ClosedMs).UTC()
		}
		if h.ClosedBy != nil {
			d.CerradoPor = *h.ClosedBy
		}
	}
	for i := range v.Reverts {
		if !d.Gone && v.Reverts[i].IncidentID != nil && *v.Reverts[i].IncidentID == id {
			d.Reversion = &v.Reverts[i]
			break
		}
	}
	if d.Reversion == nil && revertTx != nil {
		d.Reversion = &jigd.Revert{RevertTx: *revertTx}
	}
	if miembro {
		n, err := q.CountNotesOfIncident(ctx, store.CountNotesOfIncidentParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk})
		if err != nil {
			return d, false, err
		}
		d.NotasTotal = int(n)
		rows, err := q.ListIncidentNotes(ctx, store.ListIncidentNotesParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk, MaxRows: maxNotas, Skip: 0})
		if err != nil {
			return d, false, err
		}
		for _, r := range rows {
			note := Nota{Texto: r.Body, Cuando: r.CreatedAt.Time.UTC()}
			if r.AuthorHandle != nil {
				note.Autor = *r.AuthorHandle
			}
			d.Notas = append(d.Notas, note)
		}
	}
	if d.Gone && d.NotasTotal == 0 {
		return d, false, nil
	}
	o, err := q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: id, Trunk: trunk})
	switch {
	case err == nil:
		d.Dueno = o.Handle
	case !errors.Is(err, pgx.ErrNoRows):
		return d, false, err
	}
	for i, tx := range d.Incidente.Suspects {
		// El registro de cambios que guarda jighub es el de principal: el @N de otro tronco es otro cambio.
		if i == maxSospechosos || trunk != "" {
			break
		}
		rec, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
		switch {
		case err == nil:
			d.Sospechosos[tx] = Cambio{Agente: rec.Agent, Motivo: rec.Motive}
		case !errors.Is(err, pgx.ErrNoRows):
			return d, false, err
		}
	}
	return d, true, nil
}

// Archivo es el nombre con el que se descarga.
func Archivo(slug string, id int64) string {
	return "incidente-" + slug + "-" + strconv.FormatInt(id, 10) + ".md"
}

// linea deja un texto ajeno en una línea y sin caracteres que no se ven.
func linea(s string) string {
	clean, _ := issues.VisibleLine(s)
	return clean
}

// limpio quita lo que no se ve línea a línea, conservando la sangría de cada una.
func limpio(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		rest := strings.TrimLeft(l, " \t")
		lines[i] = l[:len(l)-len(rest)] + linea(rest)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// valla es una valla de código más larga que cualquiera que traiga el texto.
func valla(s string) string {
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

func fechaDe(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

func duracion(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
}

// razonIn es Razon en el idioma de ctx.
func razonIn(ctx context.Context, r string) string {
	t := textos.OrgDReasonUnknown
	switch r {
	case "multiple_culprits":
		t = textos.OrgDReasonMultiple
	case "interaction":
		t = textos.OrgDReasonInteraction
	case "no_baseline":
		t = textos.OrgDReasonNoBaseline
	case "search_exhausted":
		t = textos.OrgDReasonExhausted
	case "revert_not_clean":
		t = textos.OrgDReasonNotClean
	case "culprit_not_revertible":
		t = textos.OrgDReasonNoRevert
	case "unstable_failure":
		t = textos.OrgDReasonUnstable
	case "tip_moving":
		t = textos.OrgDReasonTipMoving
	case "auto_revert_off":
		t = textos.OrgDReasonRevertOff
	case "frozen":
		t = textos.OrgDReasonFrozen
	case "tests_failed", "failed":
		t = textos.OrgDReasonFailed
	}
	return t.T(ctx)
}

// Markdown es el informe.
func (d Datos) Markdown(now time.Time) string { return d.MarkdownIn(textos.EntregaAES(), now) }

// MarkdownIn es el informe en el idioma de ctx.
func (d Datos) MarkdownIn(ctx context.Context, now time.Time) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	seal := hex.EncodeToString(b[:])
	var out strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&out, format+"\n", a...) }
	ajeno := func(s string) {
		s = limpio(s)
		f := valla(s)
		w("%s\n\n%stext\n%s\n%s\n\n%s\n", textos.EntregaFInfInicio.T(ctx, seal), f, s, f, textos.EntregaFInfFin.T(ctx, seal))
	}

	w("%s", textos.EntregaFInfTitulo.T(ctx, d.ID, d.Proyecto))
	w("%s", textos.EntregaFInfNota.T(ctx, fechaDe(now), seal, seal))
	if d.Tronco != "" {
		w("%s", textos.EntregaFInfTronco.T(ctx, linea(d.Tronco)))
	}
	in := d.Incidente
	if d.Gone {
		w("%s", textos.EntregaFInfSinDatos.T(ctx))
	} else {
		opened := time.UnixMilli(in.OpenedMs).UTC()
		state, red := textos.EntregaFInfCerrado.T(ctx), textos.EntregaFInfSinDato.T(ctx)
		switch {
		case d.Abierto:
			state, red = textos.EntregaFInfAbierto.T(ctx), textos.EntregaFInfHastaAhora.T(ctx, duracion(now.Sub(opened)))
		case d.Descarte != nil:
			state = textos.EntregaFInfDescartado.T(ctx)
		}
		if !d.Cerrado.IsZero() {
			red = duracion(d.Cerrado.Sub(opened))
		}
		w("%s", textos.EntregaFInfResumen.T(ctx))
		w("%s", textos.EntregaFInfEstado.T(ctx, state))
		w("%s", textos.EntregaFInfPorQue.T(ctx, razonIn(ctx, in.Reason)))
		w("%s", textos.EntregaFInfRojo.T(ctx, red))
		if in.Green != 0 {
			w("%s", textos.EntregaFInfVerde.T(ctx, in.Green))
		}
	}
	if d.Dueno != "" {
		w("%s", textos.EntregaFInfTomo.T(ctx, d.Dueno))
	}
	if !d.Gone {
		w("%s", textos.EntregaFInfLinea.T(ctx))
		w("%s", textos.EntregaFInfSeAbrio.T(ctx, fechaDe(time.UnixMilli(in.OpenedMs))))
		if len(in.Suspects) > 0 {
			list := make([]string, len(in.Suspects))
			for i, tx := range in.Suspects {
				list[i] = "@" + strconv.FormatUint(tx, 10)
			}
			w("%s", textos.EntregaFInfSospechosos.T(ctx, strings.Join(list, ", ")))
		}
		if rs := in.Responsible; rs != nil {
			w("%s", textos.EntregaFInfSenalado.T(ctx, rs.Tx))
		}
		if rv := d.Reversion; rv != nil {
			at := ""
			if rv.TimeMs != 0 {
				at = fechaDe(time.UnixMilli(rv.TimeMs)) + ": "
			}
			if rv.Tx != 0 {
				w("%s", textos.EntregaFInfRevertidoCon.T(ctx, at, rv.Tx, rv.RevertTx))
			} else {
				w("%s", textos.EntregaFInfReversionCon.T(ctx, at, rv.RevertTx))
			}
		}
		switch {
		case d.Abierto:
			w("%s", textos.EntregaFInfSigue.T(ctx))
		case d.Cerrado.IsZero():
			w("%s", textos.EntregaFInfSinHora.T(ctx))
		case d.CerradoPor != 0:
			w("%s", textos.EntregaFInfCerradoPor.T(ctx, fechaDe(d.Cerrado), d.CerradoPor))
		default:
			w("%s", textos.EntregaFInfSeCerro.T(ctx, fechaDe(d.Cerrado)))
		}
		w("")
		var who []string
		for _, tx := range in.Suspects {
			if c, ok := d.Sospechosos[tx]; ok {
				who = append(who, fmt.Sprintf("@%d %s: %s", tx, linea(c.Agente), linea(c.Motivo)))
			}
		}
		if rs := in.Responsible; rs != nil {
			who = append(who, textos.EntregaFInfCulpableDe.T(ctx, rs.Tx, linea(rs.Agent), linea(rs.Motive)))
		}
		if rv := d.Reversion; rv != nil && rv.Summary != "" {
			who = append(who, textos.EntregaFInfReversion.T(ctx, linea(rv.Summary)))
		}
		if len(who) > 0 {
			w("%s", textos.EntregaFInfQuien.T(ctx))
			ajeno(strings.Join(who, "\n"))
		}
		if d.Descarte != nil {
			w("%s", textos.EntregaFInfDescarte.T(ctx))
			ajeno(linea(d.Descarte.Agent) + ": " + d.Descarte.Reason)
		}
		if len(in.Tests) > 0 {
			w("%s", textos.EntregaFInfPruebas.T(ctx))
			ajeno(strings.Join(in.Tests, "\n"))
		}
		if strings.TrimSpace(in.Summary) != "" {
			w("%s", textos.EntregaFInfSalida.T(ctx))
			ajeno(in.Summary)
		}
	}
	w("%s", textos.EntregaFInfPostmortem.T(ctx))
	switch {
	case !d.Miembro:
		w("%s", textos.EntregaFInfSoloMiembros.T(ctx))
	case len(d.Notas) == 0:
		w("%s", textos.EntregaFInfSinNotas.T(ctx))
	}
	for _, n := range d.Notas {
		author := textos.EntregaFInfEliminada.T(ctx)
		if n.Autor != "" {
			author = "@" + n.Autor
		}
		w("### %s, %s\n", author, fechaDe(n.Cuando))
		ajeno(n.Texto)
	}
	if rest := d.NotasTotal - len(d.Notas); rest > 0 {
		w("%s", textos.EntregaFInfMasNotas.T(ctx, rest))
	}
	return strings.TrimRight(out.String(), "\n") + "\n"
}
