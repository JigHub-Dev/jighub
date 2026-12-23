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

	"jighub/internal/quota"
	"jighub/internal/store"
)

// HistoryName es la entrada del zip con la historia.
const HistoryName = "historia.bundle"

const (
	historyTimeout = 10 * time.Minute // deja margen dentro del plazo del trabajo
	zipReserve     = 32 << 20         // lo que se deja libre bajo el tope del zip para el índice y el directorio
)

// HistoryContents es el aviso de lo que lleva la historia: va junto a la casilla que la pide y en el índice.
const HistoryContents = "Lleva los correos de las firmas de cada confirmación (los que trajera de Git), tal como llegaron, y todo lo que " +
	"alguna vez entró en el tronco principal, también lo borrado después, claves incluidas. No lleva los otros troncos ni etiquetas."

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
func History(p store.Project) CodeHistory {
	folder := p.Slug + "-git"
	return CodeHistory{
		Where: "En la máquina del servidor de jig de este jighub, con el mismo usuario y JIG_HOME que jigd. Desde tu equipo no se puede: " +
			"`jig clone` trae solo la punta, sin historia. Si no entras en ese servidor, pídeselo a quien lo administra.",
		Command: "jig git export --project " + p.JigdProject + " " + folder,
		Result: "Un repositorio git en " + folder + " (carpeta nueva o vacía donde jigd pueda escribir), rama main, con una confirmación " +
			"por cada @N del tronco principal. Hace falta git en esa máquina.",
		Private: "Si jig.toml tiene rutas [export] private, la orden se niega; con --include-private salen también, y esa copia no se publica.",
	}
}

// HistoryFrom es History para quien lee desde otra máquina: con remote, la dirección de jigd para `jig login`, la orden se
// ejecuta en su propio equipo. Sin ella es History.
func HistoryFrom(p store.Project, remote string) CodeHistory {
	h := History(p)
	if remote == "" {
		return h
	}
	folder := p.Slug + "-git"
	h.Where = "En tu equipo, con jig y git instalados. `jig login` se hace una vez por máquina; `jig clone` no sirve para esto: trae solo la punta."
	h.Command = "jig login " + remote + "\njig --server " + remote + " --project " + p.JigdProject + " git export " + folder
	h.Result = "Un repositorio git en " + folder + " (carpeta nueva o vacía), rama main, con una confirmación por cada @N del tronco " +
		"principal. Repetirlo solo añade lo nuevo. Hazlo antes de darte de baja: después ya no podrás entrar."
	h.Private = "Si la orden se niega (rutas [export] private en jig.toml u otra regla), pídeselo a quien administra el servidor de " +
		"jig: en su máquina es `jig git export --project " + p.JigdProject + " " + folder + "`."
	return h
}

// history mete la historia en el zip si se pidió, jig la da y cabe. Va la última: así nunca deja sin sitio a lo demás.
func (w *writing) history(ctx context.Context) error {
	w.idx.History = HistoryFrom(w.p, w.s.Remote)
	if !w.wantHistory {
		// No es un recorte: no va a las notas.
		w.idx.History.Why = "No se pidió al preparar este archivo: la casilla de la historia iba sin marcar."
		return nil
	}
	skip := func(why string) error {
		w.idx.History.Why = why
		where := "en la máquina del servidor de jig"
		if w.s.Remote != "" {
			where = "desde tu equipo"
		}
		w.note("La historia del código no va: %s Cómo llevártela, %s: %s", why, where, strings.ReplaceAll(w.idx.History.Command, "\n", " && "))
		return nil
	}
	if w.s.History == nil {
		return skip("este servidor no puede pedirla.")
	}
	room := min(w.max.HistoryBytes, w.max.ArchiveBytes-w.b.cw.n-min(zipReserve, w.max.ArchiveBytes/8))
	if room <= 0 {
		return skip("no cabe en el archivo.")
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
		return skip(skipped.Why)
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		slog.Warn("exportar proyecto: no se pudo pedir la historia", "proyecto", w.p.Slug, "error", err)
		return skip("jig no la entregó esta vez. Pide otra exportación.")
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
		return skip("el proyecto todavía no tiene cambios.")
	}
	var full *quota.Exceeded
	if err := w.s.Space.CheckRoom(ctx, w.p.OrgID, w.b.cw.n+info.Size()); errors.As(err, &full) {
		return skip("no cabe en el espacio de la organización.")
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
	w.idx.History = CodeHistory{Included: true, File: HistoryName, Tip: tip, Contents: HistoryContents,
		Open: "git clone -b main " + HistoryName + " " + w.p.Slug + "-git"}
	return nil
}
