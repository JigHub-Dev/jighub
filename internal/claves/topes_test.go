package claves_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// token es un token inventado, distinto para cada i.
func token(i int) string {
	h := sha256.Sum256([]byte(strconv.Itoa(i)))
	return "gh" + "p_" + hex.EncodeToString(h[:])[:36]
}

// lines escribe un token por línea, de from a to (sin to).
func lines(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "var t%d = \"%s\"\n", i, token(i))
	}
	return b.String()
}

func held(t *testing.T, err error, what string) string {
	t.Helper()
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != jigd.CodeSecretHeld {
		t.Fatalf("%s: tenía que retener: %v", what, err)
	}
	return je.Message
}

// Lo que ya estaba o está marcado se quita antes de cualquier tope: una clave nueva al final no se cuela.
func TestRetenerNoSeSaltaPorLlenarLaLista(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": lines(0, 150)})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	land := func(path, content string) error {
		return s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Agent: "bot", Files: []jigd.LandFile{{Path: path, Content: []byte(content)}}})
	}
	held(t, land("a.go", lines(0, 150)+lines(1000, 1001)), "tras 150 que ya estaban")

	held(t, land("b.go", lines(2000, 2150)), "150 nuevas")
	jefa, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Q.ListLeakedSecrets(ctx, store.ListLeakedSecretsParams{ProjectID: p.ID, MaxRows: claves.MaxList})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rows {
		if _, err := s.Mark(ctx, p, f.ID, claves.StateFalse, jefa.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := land("b.go", lines(2000, 2150)); err != nil {
		t.Fatalf("todas marcadas, entra: %v", err)
	}
	held(t, land("b.go", lines(2000, 2150)+lines(3000, 3001)), "tras 150 marcadas")

	if msg := held(t, land("c.go", lines(0, 2100)), "más de las que se revisan"); !strings.Contains(msg, "demasiadas") {
		t.Errorf("mensaje %q", msg)
	}
}

// La revisión tampoco corta antes de quitar las que ya estaban.
func TestLaRevisionVeLaNuevaTrasMuchasViejas(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": lines(0, 25)}, map[string]string{"a.go": lines(0, 26)})
	scanAll(t, s, p)
	rows := findings(t, s, p)
	if len(rows) != 26 || !slices.ContainsFunc(rows, func(r store.ListLeakedSecretsRow) bool { return r.Tx == 2 && r.Line == 26 }) {
		t.Fatalf("%d hallazgos; falta el de @2", len(rows))
	}
}

func TestLoEncontradoNoRetieneElArchivo(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	filler := strings.Repeat("// relleno\n", 90_000) // casi 1 MiB
	var keep []claves.Match
	for i := range 40 {
		keep = append(keep, claves.Scan("a.go", []byte(filler+lines(i, i+1)))...)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); len(keep) != 40 || grew > 10<<20 {
		t.Errorf("%d hallazgos y %d MiB retenidos", len(keep), grew>>20)
	}
	runtime.KeepAlive(keep)
}

func fill(t *testing.T, s *claves.Service, p store.Project, tx int64) {
	t.Helper()
	for i := range claves.MaxOpen {
		if _, err := s.Q.InsertLeakedSecret(context.Background(), store.InsertLeakedSecretParams{ProjectID: p.ID,
			Fingerprint: []byte("relleno" + strconv.Itoa(i)), Rule: "github", Path: "x.go", Line: 1, Tx: tx}); err != nil {
			t.Fatal(err)
		}
	}
}

// Con la lista llena la revisión no avanza, y lo que no cupo se anota cuando hay sitio.
func TestLlenaNoSePierdeNada(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"}, map[string]string{"a.go": lines(0, 1)})
	ctx := context.Background()
	fill(t, s, p, 1)
	more, err := s.Step(ctx, p)
	if more || err != nil {
		t.Fatalf("llena: %v %v", more, err)
	}
	if st, err := s.Q.GetSecretScanState(ctx, p.ID); err != nil || st.HistoryNext != 2 || st.HistoryPath != "" {
		t.Fatalf("no avanza: %+v %v", st, err)
	}
	jefa, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.Q.GetLeakedSecretByFingerprint(ctx, store.GetLeakedSecretByFingerprintParams{ProjectID: p.ID, Fingerprint: []byte("relleno0")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, p, row.ID, claves.StateFalse, jefa.ID); err != nil {
		t.Fatal(err)
	}
	scanAll(t, s, p)
	count, err := s.Q.CountLeakedSecrets(ctx, p.ID)
	if err != nil || count.Total != claves.MaxOpen+1 {
		t.Fatalf("falta la que no cabía: %+v %v", count, err)
	}
}

func TestLasRetenidasNoLlenanLaRevision(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": lines(0, 1)})
	fill(t, s, p, 0)
	scanAll(t, s, p)
	if count, err := s.Q.CountLeakedSecrets(context.Background(), p.ID); err != nil || count.OpenCount != 1 || count.HeldCount != claves.MaxOpen {
		t.Fatalf("%+v %v", count, err)
	}
}

// Un sitio en que jig falla siempre se salta a la tercera y se nombra; lo pasajero no se salta nunca.
func TestUnFalloFijoDeJigNoParaLaRevision(t *testing.T) {
	code := "Internal"
	answer := func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op == "cat" && args["path"] == "roto.go" {
			return nil, &jigd.Error{Code: code, Message: "roto"}, true
		}
		return nil, nil, false
	}
	versions := []map[string]string{{"a.go": lines(0, 1)}, {"a.go": lines(0, 1), "roto.go": "x\n", "z.go": lines(1, 2)}}
	run := func(t *testing.T, tries int) (*claves.Service, store.Project, int, bool) {
		s, p, _ := setupAnswer(t, answer, versions...)
		failed := 0
		for range tries {
			more, err := s.Step(context.Background(), p)
			if err != nil {
				failed++
			} else if !more {
				return s, p, failed, true
			}
		}
		return s, p, failed, false
	}
	t.Run("fijo", func(t *testing.T) {
		s, p, failed, done := run(t, 10)
		st, err := s.Q.GetSecretScanState(context.Background(), p.ID)
		if !done || failed != 2 || err != nil || st.UncheckedCount != 1 || !slices.Equal(st.Unchecked, []string{"@2 roto.go"}) {
			t.Fatalf("done %v, fallos %d, %+v %v", done, failed, st, err)
		}
		if n := len(findings(t, s, p)); n != 2 {
			t.Errorf("%d hallazgos: lo de después del archivo roto también se mira", n)
		}
	})
	t.Run("pasajero", func(t *testing.T) {
		code = "Busy"
		s, p, failed, done := run(t, 5)
		st, err := s.Q.GetSecretScanState(context.Background(), p.ID)
		if done || failed != 5 || err != nil || st.UncheckedCount != 0 {
			t.Fatalf("done %v, fallos %d, %+v %v", done, failed, st, err)
		}
	})
}

// Quien la escribió no la cierra habiendo otra persona que mantiene el proyecto; sola, sí.
func TestQuienLaEscribioNoLaMarca(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	// «jefa» hace entrar a nombre de otra persona: la autora es «autora».
	author := member(t, s, p.OrgID, "autora", "owner")
	held(t, s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Agent: "jefa", Author: "autora",
		Files: []jigd.LandFile{{Path: "b.go", Content: []byte(lines(0, 1))}}}), "autoría delegada")
	id := findings(t, s, p)[0].ID
	for _, state := range []string{claves.StateFalse, claves.StateRotated} {
		if _, err := s.Mark(ctx, p, id, state, author.ID); !errors.Is(err, claves.ErrOwn) {
			t.Errorf("%s por su autora: %v", state, err)
		}
	}
	jefa, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, p, id, claves.StateFalse, jefa.ID); err != nil {
		t.Fatalf("otra persona: %v", err)
	}
	if _, err := s.Mark(ctx, p, id, claves.StateOpen, author.ID); err != nil {
		t.Errorf("volver a abrir lo puede hacer cualquiera que mantenga: %v", err)
	}
}

func TestLaUnicaQueMantieneMarcaLoSuyo(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	held(t, s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Agent: "jefa",
		Files: []jigd.LandFile{{Path: "b.go", Content: []byte(lines(0, 1))}}}), "de jefa")
	jefa, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, p, findings(t, s, p)[0].ID, claves.StateFalse, jefa.ID); err != nil {
		t.Errorf("sin nadie más: %v", err)
	}
}

func TestUnColaboradorDeFueraCuentaComoOtro(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	held(t, s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Agent: "jefa",
		Files: []jigd.LandFile{{Path: "b.go", Content: []byte(lines(0, 1))}}}), "de jefa")
	jefa, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	outside := member(t, s, p.OrgID, "externa", "")
	if err := s.Q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &outside.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, p, findings(t, s, p)[0].ID, claves.StateFalse, jefa.ID); !errors.Is(err, claves.ErrOwn) {
		t.Errorf("hay otra persona que mantiene: %v", err)
	}
}

func TestLlenaDeRetenidasElMensajeNoMandaABuscarla(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	fill(t, s, p, 0)
	msg := held(t, s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Agent: "bot",
		Files: []jigd.LandFile{{Path: "b.go", Content: []byte(lines(0, 1))}}}), "llena")
	if !strings.Contains(msg, "no todas quedaron anotadas") || strings.Contains(msg, "puede marcarla en Claves") {
		t.Errorf("mensaje %q", msg)
	}
}

func TestUnaListaRecortadaNoSeDaPorRevisada(t *testing.T) {
	answer := func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op == "show" {
			return map[string]any{"tx": 1, "agent": "ana", "files": 3, "changes": []any{map[string]any{"op": "add", "path": "a.go", "size": 1}}}, nil, true
		}
		if op == "diff" {
			return map[string]any{"files": []any{map[string]any{"op": "add", "path": "a.go"}}, "matching": 3}, nil, true
		}
		return nil, nil, false
	}
	s, p, _ := setupAnswer(t, answer, map[string]string{"a.go": "package x\n"})
	scanAll(t, s, p)
	st, err := s.Q.GetSecretScanState(context.Background(), p.ID)
	if err != nil || st.UncheckedCount != 1 || !slices.Equal(st.Unchecked, []string{"@1 (lista de archivos recortada)"}) {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestUnaListaRecortadaNoEntra(t *testing.T) {
	answer := func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		if op == "diff" {
			return map[string]any{"files": []any{map[string]any{"op": "add", "path": "a.go"}}, "matching": 3}, nil, true
		}
		return nil, nil, false
	}
	s, p, _ := setupAnswer(t, answer, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	msg := held(t, s.CheckGraft(ctx, jigd.GraftInput{Project: "jig", Source: "principal@1", Squash: true}), "recortada")
	if !strings.Contains(msg, "recortada") {
		t.Errorf("mensaje %q", msg)
	}
}

func TestElAvisoNoLlegaAQuienNoPuedeVerlo(t *testing.T) {
	s, p, hub := setup(t, map[string]string{"a.go": lines(0, 1)})
	jefa, err := s.Q.GetUserByHandle(context.Background(), "jefa")
	if err != nil {
		t.Fatal(err)
	}
	// Figura entre quienes aprueban, pero ya no puede entrar cambios.
	out := member(t, s, p.OrgID, "fuera", "")
	s.Dir = keepers{[]uuid.UUID{jefa.ID, out.ID}}
	scanAll(t, s, p)
	if len(hub.events) != 1 || !slices.Equal(hub.events[0].Targets, []uuid.UUID{jefa.ID}) {
		t.Fatalf("avisos %+v", hub.events)
	}
}
