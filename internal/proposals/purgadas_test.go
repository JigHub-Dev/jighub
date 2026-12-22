package proposals_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// stored es lo que las propuestas suman a esa persona sin ningún máximo exento, y de ello lo unido.
func stored(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) (total, merged int64) {
	t.Helper()
	sum, err := store.New(pool).SumStoredFileBytes(rls.Maintenance(t.Context(), "prueba"),
		store.SumStoredFileBytesParams{PersonID: &user, OrgIds: []uuid.UUID{}})
	if err != nil {
		t.Fatal(err)
	}
	return sum.Proposals, sum.Merged
}

func mixed() proposals.Input {
	return proposals.Input{Title: "De todo", Files: []proposals.FileInput{
		{Path: "README.md", Content: []byte("# app\n\notra línea\n")},
		{Path: "nuevo.txt", Content: []byte(strings.Repeat("y\n", 20000))},
		{Path: "main.go", Delete: true},
	}}
}

func diffs(t *testing.T, changes []proposals.Change) (out []string) {
	t.Helper()
	for _, c := range changes {
		out = append(out, c.Op+" "+c.Path+"\n"+c.Diff)
	}
	return out
}

// Borrar la copia de lo que entró la quita de la base y de la cuenta; quedan la lista, las cifras, quién unió, el @N y la
// conversación, y el diff que se rearma del tronco es el que se revisó. Repetirlo no hace nada.
func TestBorrarLaCopiaDeLoUnido(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, mixed())
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.Get(ctx, p, pr.Number); err != nil {
		t.Fatal(err)
	}
	before, err := svc.Changes(ctx, pr, 0)
	if err != nil {
		t.Fatal(err)
	}
	total, merged := stored(t, pool, ana.ID)
	if merged == 0 {
		t.Fatal("la prueba necesita contenido unido")
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 1 || !rows[0].EnteredKept || rows[0].EnteredPurged || rows[0].Earlier {
		t.Fatalf("antes: %+v %v", rows, err)
	}
	for range 2 {
		if err := svc.PurgeEntered(ctx, ana, pr.ID); err != nil {
			t.Fatal(err)
		}
	}
	var content, diff int64
	if err := pool.QueryRow(ctx, "SELECT COALESCE(sum(octet_length(new_content)), 0), COALESCE(sum(octet_length(diff)), 0) FROM proposal_changes").Scan(&content, &diff); err != nil {
		t.Fatal(err)
	}
	if content != 0 || diff != 0 {
		t.Fatalf("queda copia en la base: %d de contenido y %d de diff", content, diff)
	}
	left, leftMerged := stored(t, pool, ana.ID)
	if leftMerged != 0 || left >= total-merged {
		t.Fatalf("se deja de cobrar lo borrado: %d (unido %d), antes %d (unido %d)", left, leftMerged, total, merged)
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 1 || rows[0].EnteredKept || !rows[0].EnteredPurged || rows[0].Entered != 0 {
		t.Fatalf("después: %+v %v", rows, err)
	}
	now, err := svc.Get(ctx, p, pr.Number)
	if err != nil || now.State != proposals.StateMerged || now.MergedTx != pr.MergedTx || now.MergedBy != "carmen" ||
		now.Files != pr.Files || now.Added != pr.Added || now.Removed != pr.Removed {
		t.Fatalf("la historia se queda: %+v %v", now, err)
	}
	list, err := svc.Files(ctx, now, 0)
	if err != nil || len(list) != 3 {
		t.Fatalf("lista: %+v %v", list, err)
	}
	for _, c := range list {
		if !c.Purged || c.NotCompared() {
			t.Fatalf("lista tras borrar: %+v", c)
		}
	}
	// La lista no lee nada de jig; cada archivo, al pedirlo con sesión y con cuatro lecturas como mucho.
	reads := fj.reads.Load()
	bare, err := svc.Changes(ctx, now, 0)
	if err != nil || fj.reads.Load() != reads || slices.ContainsFunc(bare, func(c proposals.Change) bool { return c.Diff != "" || !c.Rebuildable() }) {
		t.Fatalf("lista sin leer de jig: %+v %v", bare, err)
	}
	var after []proposals.Change
	for _, c := range bare {
		reads = fj.reads.Load()
		anon, _, err := svc.File(ctx, p, now, c.Path, false)
		if err != nil || anon.Diff != "" || anon.Missing != proposals.PurgedNote(now.MergedTx) || fj.reads.Load() != reads {
			t.Fatalf("sin sesión no se lee: %+v %v", anon, err)
		}
		full, found, err := svc.File(ctx, p, now, c.Path, true)
		if n := fj.reads.Load() - reads; err != nil || !found || n < 1 || n > 4 {
			t.Fatalf("un archivo: %d lecturas, %v", n, err)
		}
		after = append(after, full)
	}
	if !slices.Equal(diffs(t, after), diffs(t, before)) {
		t.Fatalf("el diff rearmado es el revisado: %v\n%q\n%q", err, diffs(t, after), diffs(t, before))
	}
	for _, c := range after {
		if c.Missing != "" || c.Shifted || c.Diff == "" {
			t.Fatalf("rearmado: %+v", c)
		}
	}
	if d, found, err := svc.FileDiff(ctx, p, now, "README.md"); err != nil || !found || !strings.Contains(d, "+otra línea") {
		t.Fatalf("diff de un archivo: %q %v %v", d, found, err)
	}
	if n := purgedEvents(t, pool, pr.Number, true); n != 1 {
		t.Fatalf("un evento aunque se repita: %d", n)
	}
}

// Ataque: solo quien paga, solo de una unida; y pedirlo sobre una abierta no la retira ni le borra nada.
func TestAtaqueBorrarLaCopiaAjena(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("extra"))
	if err != nil {
		t.Fatal(err)
	}
	kept := func(why string) {
		t.Helper()
		var content, diff, gone int
		if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE new_content IS NOT NULL), count(*) FILTER (WHERE diff <> ''),
			count(*) FILTER (WHERE purged_bytes IS NOT NULL) FROM proposal_changes`).Scan(&content, &diff, &gone); err != nil {
			t.Fatal(err)
		}
		if content != 1 || diff != 1 || gone != 0 {
			t.Fatalf("%s: %d %d %d", why, content, diff, gone)
		}
	}
	if err := svc.PurgeEntered(ctx, ana, pr.ID); !proposals.IsUserError(err) {
		t.Fatalf("una abierta no está unida: %v", err)
	}
	if now, err := svc.Get(ctx, p, pr.Number); err != nil || now.State != proposals.StateOpen {
		t.Fatalf("sigue abierta: %+v %v", now, err)
	}
	kept("abierta")
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	// Quien la unió no paga la copia: ni la suya ni la de la autora.
	for _, purge := range []func() error{
		func() error { return svc.PurgeEntered(ctx, carmen, pr.ID) },
		func() error { return svc.Purge(ctx, carmen, pr.ID) },
	} {
		if err := purge(); err != proposals.ErrNotFound {
			t.Fatalf("quien no paga no borra: %v", err)
		}
	}
	kept("ajena")
	// Con la copia borrada no se vuelve a meter nada: una unida no admite versiones, así que no acumula gratis.
	if err := svc.PurgeEntered(ctx, ana, pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddRevision(ctx, p, ana, pr.Number, big("otra")); !proposals.IsUserError(err) {
		t.Fatalf("una unida no admite versiones: %v", err)
	}
}

// Ataque: aunque algo volviera a mirar una purgada como si se pudiera unir o editar, un archivo sin copia no es un archivo vacío.
func TestAtaqueLoBorradoNoEsUnArchivoVacio(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("extra"))
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeEntered(ctx, ana, pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE proposals SET state = 'open', merged_tx = NULL, merged_at = NULL, merged_by_id = NULL, merged_by_name = NULL, authorship = NULL"); err != nil {
		t.Fatal(err)
	}
	lands := len(fj.lands)
	for name, do := range map[string]func() error{
		"unir":      func() error { _, err := svc.Merge(ctx, p, "/x", carmen, pr.Number, pr.Rev); return err },
		"al día":    func() error { _, err := svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); return err },
		"precargar": func() error { _, _, err := svc.ContentsOnTip(ctx, p, pr); return err },
		"sugerencia": func() error {
			_, err := svc.ApplySuggestion(ctx, p, carmen, pr.Number, pr.Rev, proposals.Suggestion{Path: "README.md", At: 1, Line: 1})
			return err
		},
	} {
		if err := do(); !proposals.IsUserError(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(fj.lands) != lands {
		t.Fatalf("no entra nada en jig: %+v", fj.lands[lands:])
	}
}

// El tronco había cambiado al unir: se enseña lo que entró y se dice; y si ya no hay de dónde, se dice, sin diff vacío.
func TestCopiaBorradaConElTroncoMovidoOSinTronco(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	base := "uno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\nocho\nnueve\ndiez\n"
	fj.seed("app", map[string]string{"doc.txt": base})
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Final", Files: []proposals.FileInput{{Path: "doc.txt", Content: []byte(strings.Replace(base, "diez", "DIEZ", 1))}}})
	if err != nil {
		t.Fatal(err)
	}
	fj.seed("app", map[string]string{"doc.txt": strings.Replace(base, "uno", "UNO", 1)})
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeEntered(ctx, ana, pr.ID); err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.Get(ctx, p, pr.Number); err != nil {
		t.Fatal(err)
	}
	file := func() proposals.Change {
		t.Helper()
		c, found, err := svc.File(ctx, p, pr, "doc.txt", true)
		if err != nil || !found {
			t.Fatal(found, err)
		}
		return c
	}
	if c := file(); !c.Shifted || c.Missing != "" || !strings.Contains(c.Diff, "+DIEZ") || strings.Contains(c.Diff, "+UNO") {
		t.Fatalf("lo que entró: %+v", c)
	}
	// Con jig sin contestar, anclar un comentario dice por qué, no que la línea no está.
	fj.readErr = errors.New("jig caído")
	if _, _, err := svc.FileDiff(ctx, p, pr, "doc.txt"); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "no se pudo leer del tronco") {
		t.Fatalf("jig caído: %v", err)
	}
	fj.readErr = nil
	delete(fj.trees["app"], pr.MergedTx)
	if c := file(); c.Diff != "" || c.Missing == "" || c.NotCompared() {
		t.Fatalf("sin tronco se dice: %+v", c)
	}
	pr.MergedTx = 0
	if c := file(); c.Missing == "" {
		t.Fatalf("sin @N se dice: %+v", c)
	}
}
