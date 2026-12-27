package projectexport

// La historia del código va en `historia.bundle`, el `git bundle` que jig entrega por `git_bundle`. Cuando no puede ir, la
// página, `LEEME.md` e `indice.json` dicen por qué y dan la orden del espejo git de jig (`jig help git`). Con jigd abierto por
// red se ejecuta desde el equipo de la persona (jig arma el repositorio allí con el mismo `git_bundle`); si no, solo en la
// máquina de jigd.

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// HistoryName es la entrada del zip con la historia.
const HistoryName = "historia.bundle"

const (
	historyTimeout = 10 * time.Minute // deja margen dentro del plazo del trabajo
	zipReserve     = 32 << 20         // lo que se deja libre bajo el tope del zip para el índice y el directorio
)

// HistoryContents es el aviso de lo que lleva la historia: va junto a la casilla que la pide y en el índice.
var HistoryContents = textos.EntregaDHistoryContents.En(idioma.ES)

// HistoryContentsIn es HistoryContents en el idioma de ctx.
func HistoryContentsIn(ctx context.Context) string { return textos.EntregaDHistoryContents.T(ctx) }

// HistorySource deja en path un `git bundle` de la rama principal de p, de max bytes como mucho, y devuelve el @N hasta el que
// llega. Si no puede darlo devuelve un *Skipped con el porqué. La pone la web, que tiene el cliente de jigd.
type HistorySource func(ctx context.Context, p store.Project, path string, max int64) (uint64, error)

// CodeHistory es la historia del código en el índice: dónde está y cómo abrirla, o por qué falta y cómo llevársela.
type CodeHistory struct {
	Included bool   `json:"incluida"`
	File     string `json:"archivo,omitempty"`
	Tip      uint64 `json:"hasta,omitempty"`
	Open     string `json:"como_abrirla,omitempty"`
	Contents string `json:"que_lleva,omitempty"`
	Why      string `json:"por_que_no,omitempty"`
	Where    string `json:"donde_se_ejecuta,omitempty"`
	Command  string `json:"orden,omitempty"`
	Result   string `json:"que_deja,omitempty"`
	Private  string `json:"rutas_privadas,omitempty"`
}

// History es lo que se dice cuando la historia no va: la orden de p, con su nombre en jigd.
func History(p store.Project) CodeHistory { return HistoryIn(textos.EntregaAES(), p) }

// HistoryIn es History en el idioma de ctx.
func HistoryIn(ctx context.Context, p store.Project) CodeHistory {
	folder := p.Slug + "-git"
	return CodeHistory{
		Where:   textos.EntregaDHistWhereServer.T(ctx),
		Command: "jig git export --project " + p.JigdProject + " " + folder,
		Result:  textos.EntregaDHistResultServer.T(ctx, folder),
		Private: textos.EntregaDHistPrivateServer.T(ctx),
	}
}

// HistoryFrom es History para quien lee desde otra máquina: con remote, la dirección de jigd para `jig login`, la orden se
// ejecuta en su propio equipo. Sin ella es History.
func HistoryFrom(p store.Project, remote string) CodeHistory {
	return historyFromIn(textos.EntregaAES(), p, remote)
}

func historyFromIn(ctx context.Context, p store.Project, remote string) CodeHistory {
	h := HistoryIn(ctx, p)
	if remote == "" {
		return h
	}
	folder := p.Slug + "-git"
	h.Where = textos.EntregaDHistWhereLocal.T(ctx)
	h.Command = "jig login " + remote + "\njig --server " + remote + " --project " + p.JigdProject + " git export " + folder
	h.Result = textos.EntregaDHistResultLocal.T(ctx, folder)
	h.Private = textos.EntregaDHistPrivateLocal.T(ctx, p.JigdProject, folder)
	return h
}

// history mete la historia en el zip si se pidió, jig la da y cabe. Va la última: así nunca deja sin sitio a lo demás.
func (w *writing) history(ctx context.Context) error {
	w.idx.History = HistoryFrom(w.p, w.s.Remote)
	// El índice lo lleva en español; el LEEME busca la traducción por ese texto.
	w.sayT(func(ctx context.Context) string { return historyFromIn(ctx, w.p, w.s.Remote).Where })
	w.sayT(func(ctx context.Context) string { return historyFromIn(ctx, w.p, w.s.Remote).Result })
	w.sayT(func(ctx context.Context) string { return historyFromIn(ctx, w.p, w.s.Remote).Private })
	if !w.wantHistory {
		// No es un recorte: no va a las notas.
		w.idx.History.Why = w.sayT(textos.EntregaDHistNotAsked.T)
		return nil
	}
	skip := func(why textos.EntregaAFrase) error {
		w.idx.History.Why = w.sayT(why)
		where := textos.EntregaDHistOnServer
		if w.s.Remote != "" {
			where = textos.EntregaDHistFromYours
		}
		command := strings.ReplaceAll(w.idx.History.Command, "\n", " && ")
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaDHistMissing.T(ctx, why(ctx), where.T(ctx), command)
		})
		return nil
	}
	if w.s.History == nil {
		return skip(textos.EntregaDHistCannotAsk.T)
	}
	room := min(w.max.HistoryBytes, w.max.ArchiveBytes-w.b.cw.n-min(zipReserve, w.max.ArchiveBytes/8))
	if room <= 0 {
		return skip(textos.EntregaDHistTooBig.T)
	}
	// Termina en .part y empieza por el id: si el proceso muere, el barrido la borra.
	tmp, err := os.CreateTemp(w.s.dir(), w.id.String()+"-historia-*.part")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Close(); err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	tip, err := w.s.History(bounded, w.p, name, room)
	var skipped *Skipped
	switch {
	case errors.As(err, &skipped):
		return skip(skipped.In)
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		slog.Warn("exportar proyecto: no se pudo pedir la historia", "proyecto", w.p.Slug, "error", err)
		return skip(textos.EntregaDHistNotDelivered.T)
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return skip(textos.EntregaDHistNoChanges.T)
	}
	var full *quota.Exceeded
	if err := w.s.Space.CheckDownload(ctx, w.p.OrgID, w.b.cw.n+info.Size()); errors.As(err, &full) {
		return skip(textos.EntregaDHistOrgSpace.T)
	} else if err != nil {
		return err
	}
	// Un bundle ya viene comprimido.
	out, _, ok, err := w.b.create(HistoryName, zip.Store, false)
	if err != nil || !ok {
		return err
	}
	if _, err := io.Copy(out, f); err != nil {
		return err
	}
	w.sayT(textos.EntregaDHistoryContents.T)
	w.idx.History = CodeHistory{Included: true, File: HistoryName, Tip: tip, Contents: HistoryContents,
		Open: "git clone -b main " + HistoryName + " " + w.p.Slug + "-git"}
	return nil
}
