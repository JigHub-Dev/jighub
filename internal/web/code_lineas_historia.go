package web

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/claves"
	"jighub/internal/highlight"
	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// `/{org}/{proj}/historia-lineas/[@N/]ruta?l=10-30`: por qué cambios pasó ese tramo del archivo, con su motivo y su trozo de diff
// (docs/diseno/HISTORIA-DE-LINEAS.md). Solo lectura, con los permisos de ver el código; las claves reconocidas salen tapadas.

const (
	// lineHistoryMemory: el archivo del que se parte, su resaltado y los diffs que se van mirando, de uno en uno.
	lineHistoryMemory = 32 << 20
	// lineHistoryShown son las líneas actuales del tramo que se pintan arriba; el resto se ve en el archivo.
	lineHistoryShown = 60
)

// LineHistoryVM es el dato de la historia de un tramo de líneas.
type LineHistoryVM struct {
	Page
	L        codeLinks
	Path     string
	Form     string // lo escrito en el campo de líneas
	From, To int
	Now      []QuoteRow // el tramo tal como está en L.Tx
	NowMore  int
	Steps    []LineStepRow
	Ran      bool   // hubo recorrido
	Note     string // por qué se dejó de mirar
	Next     string // dirección para seguir con lo anterior
	Ask      string // por qué no hay recorrido
}

// LineStepRow es un cambio que tocó el tramo.
type LineStepRow struct {
	histlineas.Step
	Motive string
	State  TxState
	// FormatOnly: el proyecto lo lista como cambio de solo formato (blame.IgnoreFile).
	FormatOnly bool
}

func stepMotive(r *LineStepRow) *string { return &r.Motive }

// blockSpan es el tramo `12` o `12-30` de un bloque de la autoría, sin pasar del más largo que se sigue.
func blockSpan(from, count int) string {
	count = min(count, histlineas.MaxLines)
	if count <= 1 {
		return strconv.Itoa(from)
	}
	return strconv.Itoa(from) + "-" + strconv.Itoa(from+count-1)
}

// Span es «línea 3» o «líneas 3 a 9».
func (r LineStepRow) Span() string { return LineQuoteVM{From: r.From, To: r.To}.Span() }

// Anchor es el `#L3-L9` del tramo en la vista del archivo.
func (r LineStepRow) Anchor() string { return lineAnchor(r.From, r.To) }

func lineAnchor(from, to int) string {
	if from == to {
		return "#L" + strconv.Itoa(from)
	}
	return "#L" + strconv.Itoa(from) + "-L" + strconv.Itoa(to)
}

// LineHistory es la dirección de la historia de líneas de un archivo en este @N; le falta `?l=`.
func (l codeLinks) LineHistory(p string) string {
	return l.Base + "/historia-lineas/" + refSeg(l.Trunk, l.Tx) + "/" + escPath(p)
}

func lineRowClass(kind byte) string {
	switch kind {
	case '+':
		return "hlin-mas"
	case '-':
		return "hlin-menos"
	}
	return "hlin-igual"
}

func lineNumber(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (s *Server) codeLineHistory(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	rel, err := cleanPath(cr.Rest)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Historia de líneas")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, cr.Tx, cr.HasRef)
	if !ok {
		return
	}
	p := ref.Project
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	info, err := s.catMemo(ctx, p, rf.Tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			s.fail(w, r, http.StatusNotFound, "Ese archivo no existe en @"+strconv.FormatUint(rf.Tx, 10), "Pudo crearse después o borrarse antes. Mira su historia para saber en qué @N estuvo.")
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	vm := LineHistoryVM{Page: pg, L: l, Path: rel, Form: r.URL.Query().Get("l")}
	vm.Title = "Historia de líneas de " + rel + " · " + p.Name
	crumbs := s.pathCrumbs(l, rel, true)
	crumbs[len(crumbs)-1].Href = l.File(rel)
	vm.Crumbs = append(append(vm.Crumbs, crumbs...), Crumb{Label: "historia de líneas"})
	ask := func(status int, why string) {
		vm.Ask = why
		s.render(w, r, status, lineHistoryPage(vm))
	}
	if info.Kind == "dir" || info.Kind == "symlink" || info.Kind == "link" || info.Target != "" || info.Size > histlineas.MaxFile {
		ask(http.StatusOK, "Solo se sigue dentro de archivos de texto de hasta 1 MiB.")
		return
	}
	if strings.TrimSpace(vm.Form) == "" {
		ask(http.StatusOK, "Escribe qué líneas quieres seguir: una (12) o un tramo (12-30).")
		return
	}
	from, to, err := histlineas.ParseSpan(vm.Form)
	if err != nil || to-from+1 > histlineas.MaxLines {
		ask(http.StatusBadRequest, "Escribe una línea (12) o un tramo (12-30) de "+strconv.Itoa(histlineas.MaxLines)+" líneas como mucho.")
		return
	}
	release, ok := histlineas.Gate.Acquire(ctx)
	if !ok {
		w.Header().Set("Retry-After", "5")
		s.fail(w, r, http.StatusServiceUnavailable, "Hay demasiadas historias de líneas a la vez", "Vuelve a cargar en unos segundos.")
		return
	}
	defer release()
	data, _, err := s.readMemo(ctx, p, rf.Tx, rel, histlineas.MaxFile, info.Hash, info.Size)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if !utf8.Valid(data) || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		ask(http.StatusOK, "Este archivo es binario: no tiene líneas que seguir.")
		return
	}
	// Como la cita de líneas: el mismo corte que la vista (comparten el resaltado) y las claves tapadas sobre el texto entero.
	if cut := lineCut(data, maxViewLines+1); cut < len(data) {
		data = data[:cut]
	}
	text := highlight.Normalize(data)
	masked, ok := claves.RedactFile(text)
	if !ok {
		ask(http.StatusOK, "El archivo tiene demasiadas cosas con forma de clave: no se enseña.")
		return
	}
	hash := info.Hash
	if masked != text {
		data, hash = []byte(masked+"\n"), hash+":tapado"
	}
	raw := strings.Split(masked, "\n")
	if len(data) == 0 || from > len(raw) {
		ask(http.StatusBadRequest, "El archivo tiene "+plural(histlineas.CountLines(data), "línea", "líneas")+".")
		return
	}
	to = min(to, len(raw))
	vm.From, vm.To = from, to
	shown := min(to, from+lineHistoryShown-1)
	vm.Now, vm.NowMore = quoteRows(raw, s.highlighted(ctx, hash, rel, data).Lines, from, shown), to-shown

	res, err := histlineas.Walk(ctx, s.jd, p.JigdProject, histlineas.Point{Tx: rf.Tx, Path: rel, From: from, To: to})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Ran, vm.Note = true, res.Why()
	for _, step := range res.Steps {
		vm.Steps = append(vm.Steps, LineStepRow{Step: step, Motive: step.Record.Motive, State: pg.Status.stateOf(step.Record)})
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Steps, stepMotive)...)
	if len(vm.Steps) > 0 { // sin la lista no se marca nada
		if ignored, err := blame.ReadIgnored(ctx, s.jd, p.JigdProject, 0); err != nil {
			s.logErr(r, err)
		} else {
			for i := range vm.Steps {
				vm.Steps[i].FormatOnly = ignored[vm.Steps[i].Record.Tx]
			}
		}
	}
	if n := res.Next; n != nil {
		vm.Next = codeLinks{Base: l.Base, Trunk: l.Trunk, Tx: n.Tx}.LineHistory(n.Path) + "?l=" + strconv.Itoa(n.From) + "-" + strconv.Itoa(n.To)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	s.render(w, r, http.StatusOK, lineHistoryPage(vm))
}
