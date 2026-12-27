package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/ansi"
	"jighub/internal/enclaro"
)

type cancelVerificationInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerVerification(srv *mcp.Server, s *session) {
	add(srv, "flaky_tests", "Pruebas inestables", "Pruebas inestables del proyecto; con all, también las que fallan seguidas. Llegan 20 como mucho por orden alfabético: que falte una no quiere decir que no falle. Mírala antes de culpar a tu cambio.", true, s.flakyTests)
	add(srv, "cancel_verification", "Cancelar la corrida de verificación", "Detiene la corrida de verificación en marcha sin culpar ni revertir. Solo si te lo pidieron o ya no sirve. Pide project.settings y mantener el proyecto.", false, s.cancelVerification)
	add(srv, "test_history", "Historia de una prueba", "Antes de arreglar una prueba roja: si falla ahora, desde qué @N, en qué corridas desde el último verde, qué se revirtió por ella y quién la tiene tomada. Dice también lo que jig no guarda.", true, s.testHistory)
	add(srv, "path_failures", "Pruebas rotas al tocar una ruta", "Pruebas que se rompieron al tocar un archivo o carpeta (no es su cobertura). Míralo antes de tocar algo delicado.", true, s.pathFailures)
	add(srv, "verification_runs", "Corridas del verificador", "Las corridas del verificador, la más nueva primero: hasta qué @N llegó cada una, si pasó, cuántas pruebas fallaron y cuánto tardó. Para saber por qué falló algo, why_red.", true, s.verificationRuns)
	add(srv, "why_red", "Por qué está rojo", "Úsala primero si el tronco está rojo: qué falla, desde qué @N, sospechosos, lo revertido, el incidente y el final del registro. Con change, por qué te revirtieron ese @N y cómo recuperarlo.", true, s.whyRed)
}

func (s *session) cancelVerification(ctx context.Context, in cancelVerificationInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Cancelled bool   `json:"cancelled"`
		Tip       uint64 `json:"tip"`
	}
	if err := s.call(ctx, http.MethodPost, base+"/verification/cancel", nil, &out); err != nil {
		return "", err
	}
	t := &text{}
	if out.Cancelled {
		t.line(s.dice("Cancelada la corrida sobre @%d."), out.Tip)
	} else {
		t.line("%s", s.dice("No había ninguna corrida en marcha."))
	}
	return t.finish(), nil
}

// heldRevert es una sospecha que el verificador no revierte solo.
type heldRevert struct {
	Tx       uint64   `json:"tx"`
	Agent    string   `json:"agent"`
	Tests    []string `json:"tests"`
	Said     []string `json:"said"`
	StillRed bool     `json:"still_red"`
	// Solo en lo revertido que volvió en parte.
	RevertedBy uint64   `json:"reverted_by"`
	BackBy     uint64   `json:"back_by"`
	BackPaths  []string `json:"back_paths"`
}

// heldRevertLines va siempre dentro de las marcas de texto ajeno.
func heldRevertLines(t *text, h heldRevert) {
	red := ""
	if h.StillRed {
		red = ", sigue en rojo"
	}
	back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, func(s string) string { return t.inline(s, 200) })
	if back != "" {
		t.line("Sospecha sobre @%d, de %s%s: %s. La decide quien puede entrar cambios.", h.Tx, t.inline(h.Agent, 80), red, back)
	} else {
		t.line("Sospecha sin revertir sobre @%d, de %s%s: la decide quien puede entrar cambios (revertir o arreglar).", h.Tx, t.inline(h.Agent, 80), red)
	}
	if len(h.Tests) > 0 {
		t.line("  Fallan: %s", t.inline(strings.Join(h.Tests, ", "), 400))
	}
	for _, s := range h.Said {
		t.line("  jig: %s", t.inline(s, 300))
	}
}

type whyRedInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change,omitempty" jsonschema:"un @N: en vez de lo del tronco, por qué se revirtió ese cambio"`
	Run     uint64 `json:"run,omitempty" jsonschema:"el run de una corrida anterior (verification_runs): solo su registro; no va con change"`
	windowInput
	textInput
	textFromInput
}

// whyRed: lo que escribió otra persona (o imprimió el código probado) va entero entre las marcas.
func (s *session) whyRed(ctx context.Context, in whyRedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	type change struct {
		Tx     uint64 `json:"tx"`
		Agent  string `json:"agent"`
		Motive string `json:"motive"`
	}
	var out struct {
		Change *struct {
			Tx        uint64   `json:"tx"`
			Agent     string   `json:"agent"`
			Motive    string   `json:"motive"`
			State     string   `json:"state"`
			RevertTx  uint64   `json:"revert_tx"`
			Summary   string   `json:"summary"`
			Followups []change `json:"followups"`
		} `json:"change"`
		Enabled   bool   `json:"enabled"`
		Red       bool   `json:"red"`
		Status    string `json:"status"`
		Tip       uint64 `json:"tip"`
		Running   bool   `json:"running"`
		LastGreen uint64 `json:"last_green"`
		Since     uint64 `json:"since"`
		Incident  *struct {
			ID       int64     `json:"id"`
			Reason   string    `json:"reason"`
			Summary  string    `json:"summary"`
			OpenedAt time.Time `json:"opened_at"`
			URL      string    `json:"url"`
		} `json:"incident"`
		Tests []struct {
			Test  string `json:"test"`
			File  string `json:"file"`
			Line  int    `json:"line"`
			Flaky bool   `json:"flaky"`
		} `json:"tests"`
		TestsTotal int `json:"tests_total"`
		Checks     []struct {
			Tx      uint64 `json:"tx"`
			Name    string `json:"name"`
			State   string `json:"state"`
			Summary string `json:"summary"`
			URL     string `json:"url"`
		} `json:"checks"`
		Suspects []change `json:"suspects"`
		Culprit  *change  `json:"culprit"`
		Reverts  []struct {
			Tx       uint64   `json:"tx"`
			RevertTx uint64   `json:"revert_tx"`
			Agent    string   `json:"agent"`
			Motive   string   `json:"motive"`
			Tests    []string `json:"tests"`
			Recover  string   `json:"recover"`
		} `json:"reverts"`
		Held  []heldRevert `json:"held"`
		Owner *struct {
			Handle string `json:"handle"`
			Stale  bool   `json:"stale"`
		} `json:"owner"`
		Notes []struct {
			Author string    `json:"author"`
			At     time.Time `json:"at"`
			Body   string    `json:"body"`
		} `json:"notes"`
		NotesTotal int `json:"notes_total"`
		Log        *struct {
			Tip       uint64 `json:"tip"`
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
		} `json:"log"`
		Hidden bool `json:"members_only_hidden"`
	}
	path, q := base+"/verification/why", url.Values{}
	if in.Change > 0 {
		q.Set("change", strconv.FormatUint(in.Change, 10))
	}
	if in.Run > 0 {
		q.Set("run", strconv.FormatUint(in.Run, 10))
	}
	if in.Run > 0 || in.asked() || strings.HasPrefix(in.TextFrom, "log@") {
		q.Set("log", "full")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.asked() || (in.Run > 0 && in.TextFrom == "") { // solo el registro: lo demás ya se leyó sin estos campos
		switch {
		case out.Log != nil:
			logSlice(t, "Registro de la corrida sobre @"+strconv.FormatUint(out.Log.Tip, 10), out.Log.Text, in.windowInput)
		case out.Hidden:
			t.line("El registro es de los miembros del proyecto.")
		default:
			t.line("No hay registro: ni incidente abierto ni corrida guardada de ese cambio (con change, el @N de uno revertido).")
		}
		return t.finish(), nil
	}
	if in.TextFrom != "" {
		id, from, err := splitTextFrom(in.TextFrom)
		if err != nil {
			return "", err
		}
		if l := out.Log; l != nil && id == "log" {
			t.line("Registro de la corrida sobre @%d, desde el carácter %d:", l.Tip, from)
			t.open()
			t.longCode(ansi.Strip(l.Text), from, restChunk, id)
			t.close()
			return t.finish(), nil
		}
		for _, n := range out.Notes {
			if noteID(n.At) == id {
				t.line("Nota, desde el carácter %d:", from)
				t.open()
				t.line("de @%s:", t.inline(n.Author, 80))
				t.longMarkdown(n.Body, from, restChunk, id)
				t.close()
				return t.finish(), nil
			}
		}
		return "", errors.New("aquí no hay ese texto: repite con el mismo change y el «text_from» del aviso")
	}
	if f := out.Change; f != nil {
		switch f.State {
		case "reverted":
			t.line("@%d está REVERTIDO por @%d.", f.Tx, f.RevertTx)
		case "suspect":
			t.line("@%d está entre los sospechosos del rojo; todavía no se revirtió.", f.Tx)
		case "green":
			t.line("@%d sigue en pie y el verificador ya pasó por él.", f.Tx)
		default:
			t.line("@%d sigue en pie y aún no se ha verificado.", f.Tx)
		}
	}
	switch {
	case !out.Enabled:
		t.line("La verificación está apagada en este proyecto.")
	case out.Red:
		t.line("ROJO. Tronco @%d, último verde @%d; el fallo entró en @%d o después.", out.Tip, out.LastGreen, out.Since)
	case out.Status == "green":
		t.line("No está rojo: en verde hasta @%d.", out.Tip)
	default:
		t.line("No hay incidente abierto: tronco @%d, último verde @%d, con cambios sin verificar.", out.Tip, out.LastGreen)
	}
	if out.Running {
		t.line("Hay una corrida en marcha.")
	}
	if i := out.Incident; i != nil {
		t.inProject(i.URL)
		owner := "sin dueño: tómalo con update_incident si vas a arreglarlo"
		if out.Owner != nil {
			owner = "lo tiene @" + t.inline(out.Owner.Handle, 80)
			if out.Owner.Stale {
				owner += ", sin señales hace rato: puedes relevarlo con update_incident claim"
			}
		}
		t.line("Incidente #%d, abierto %s, %s.", i.ID, day(i.OpenedAt), owner)
	}
	if out.Culprit != nil {
		t.line("Culpable según jig: @%d.", out.Culprit.Tx)
	}
	if out.Change == nil && out.Incident == nil && len(out.Checks) == 0 && len(out.Reverts) == 0 && len(out.Held) == 0 {
		return t.finish(), nil
	}
	t.open()
	if f := out.Change; f != nil {
		t.line("Cambio @%d de %s: %s", f.Tx, t.inline(f.Agent, 80), t.inline(f.Motive, 200))
		if f.Summary != "" {
			t.line("Por qué se revirtió: %s", t.inline(f.Summary, 600))
		}
		for _, x := range f.Followups {
			t.line("Ya hay quien lo arregla o lo vuelve a entrar: @%d %s: %s", x.Tx, t.inline(x.Agent, 80), t.inline(x.Motive, 200))
		}
	}
	if i := out.Incident; i != nil {
		t.line("Motivo: %s. %s", t.inline(enclaro.RazonDeIncidente(i.Reason), 100), t.inline(i.Summary, 400))
	}
	if len(out.Tests) > 0 {
		t.line("Pruebas que fallan (%d):", out.TestsTotal)
		for _, f := range out.Tests {
			where := ""
			if f.File != "" {
				where = " en " + t.path(f.File) + ":" + strconv.Itoa(f.Line)
			}
			if f.Flaky {
				where += " (inestable)"
			}
			t.line("  %s%s", t.inline(f.Test, 200), where)
		}
		t.line("La historia de una: test_history con test=su nombre.")
	}
	for _, c := range out.Checks {
		t.line("Comprobación %s en @%d: %s. %s %s", t.inline(c.Name, 100), c.Tx, t.inline(enClaraF(c.State), 30), t.inline(c.Summary, 300), t.inline(c.URL, 300))
	}
	for _, c := range out.Suspects {
		t.line("Sospechoso @%d %s: %s", c.Tx, t.inline(c.Agent, 80), t.inline(c.Motive, 200))
	}
	for _, rv := range out.Reverts {
		t.line("Revertido @%d (con @%d), de %s: %s", rv.Tx, rv.RevertTx, t.inline(rv.Agent, 80), t.inline(rv.Motive, 200))
		if rv.Recover != "" {
			t.line("  Con jig: %s", t.inline(rv.Recover, 300))
		}
	}
	for _, h := range out.Held {
		heldRevertLines(t, h)
	}
	for _, n := range out.Notes {
		t.line("Nota de @%s, %s:", t.inline(n.Author, 80), day(n.At))
		t.longMarkdown(n.Body, 0, 2000, noteID(n.At))
	}
	if l := out.Log; l != nil {
		head := ""
		if l.Truncated {
			head = " (solo el final)"
		}
		t.line("Registro de la corrida sobre @%d%s:", l.Tip, head)
		t.logTail(ansi.Strip(l.Text), 9000)
	}
	t.close()
	if out.Log != nil && out.Log.Truncated {
		t.line("El registro va recortado: why_red con los mismos datos y search=error|FAIL|panic lo busca entero (lo que jig guarda), o from_line=1.")
	}
	if len(out.Suspects) > 0 || out.Culprit != nil {
		t.line("Para ver un sospechoso: get_review con change y, con path, su diff. Para arreglarlo, write_files o propose_change; para quitarlo, revert_changes (sin confirm primero).")
	}
	if len(out.Reverts) > 0 {
		t.line("Para recuperar lo revertido sin jig: mira lo que cambiaba (get_review con change), corrígelo y vuelve a entrarlo con write_files o propose_change. " +
			"Si no había nada que corregir, revert_changes con el @N de la reversión (el que va entre paréntesis) lo repone tal cual; si el proyecto exige revisión, solo por propuesta.")
	}
	if out.Hidden {
		t.line("Las notas y el registro son de los miembros del proyecto.")
	}
	if out.NotesTotal > len(out.Notes) {
		t.line("Hay %d notas; arriba van las últimas. Las demás, con incidents.", out.NotesTotal)
	}
	return t.finish(), nil
}

type flakyTestsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	All     bool   `json:"all,omitempty" jsonschema:"true: también las que fallan seguidas, no solo las inestables; no son todas las que han fallado alguna vez"`
	cursorInput
	textInput
}

func (s *session) flakyTests(ctx context.Context, in flakyTestsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out page[struct {
		Test        string     `json:"test"`
		Fails       int        `json:"fails"`
		FlakyPasses int        `json:"flaky_passes"`
		Unstable    bool       `json:"unstable"`
		Last        *time.Time `json:"last_failed_at"`
	}]
	path, none := base+"/verification/flaky-tests?limit=50", "El verificador no da ninguna prueba inestable (entrega 20 como mucho, en orden alfabético)."
	if in.All {
		path, none = path+"&all=true", "El verificador no da ninguna prueba: solo guarda las que fallan seguidas o han pasado al reintentar."
	}
	if err := s.get(ctx, withCursor(path, in.Cursor), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Data) == 0 {
		t.line("%s", none)
		return t.finish(), nil
	}
	t.open() // los nombres los pone quien escribe las pruebas
	for _, x := range out.Data {
		extra := ""
		if x.Unstable {
			extra = ", inestable"
		}
		if x.Last != nil {
			extra += ", última " + day(*x.Last)
		}
		t.line("%s: fallos %d, pasó al reintentar %d%s", t.inline(x.Test, 200), x.Fails, x.FlakyPasses, extra)
	}
	t.close()
	out.more(t)
	return t.finish(), nil
}
