package purgados

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

func TestLineas(t *testing.T) {
	p, id := uuid.New(), uuid.New()
	from, to := time.UnixMicro(1_700_000_000_123_456), time.UnixMicro(1_700_000_100_000_001)
	all := []Entry{
		NewRow(Comment, p, id), NewRow(Content, p, id), NewRow(Entered, p, id), NewVersion(p, id, from, to),
		NewReview(p, id, "body"), NewSummary(p, 12, from),
		{At: now(), Kind: Version, Project: p, ID: id, From: from, To: to, Copy: 17},
		{At: now(), Kind: IssueTitle, Project: p, Number: 3, From: from, To: to},
		NewRow(RetiredSnippet, uuid.Nil, id), NewRow(RetiredSnippetComment, uuid.Nil, id),
		{At: now(), Kind: RetiredSnippetVersion, ID: id, Number: 2},
		{At: now(), Kind: ProposalTitle, Project: p, Number: 4, From: from, To: to},
		NewRow(Image, p, id),
		NewProjectGone(p, "0b9d2c1e-5a1f-4c3b-9a2e-7f1d2c3b4a5e"), NewProjectGone(p, ""),
		{At: now(), Kind: ProjectKept, Project: p, From: now(), By: "ana-2"},
	}
	text := ""
	for _, e := range all {
		text += e.Line() + "\n"
	}
	got, halves, err := Parse(text)
	if err != nil || halves != 0 || len(got) != len(all) {
		t.Fatalf("%d %d %v", len(got), halves, err)
	}
	for i := range all {
		if got[i].Line() != all[i].Line() {
			t.Errorf("%s != %s", got[i].Line(), all[i].Line())
		}
	}
}

type base struct {
	store.Querier
	lines []string
}

func (b base) ListPurgedLines(context.Context) ([]string, error) { return b.lines, nil }

// Con una línea que no se entiende, rehacer aparta el archivo y escribe otro con lo legible y lo de la base.
func TestRehacerApartaLoIlegible(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	l := In(dir)
	inBase, inFile := NewRow(Comment, uuid.New(), uuid.New()).Line(), NewRow(Comment, uuid.New(), uuid.New()).Line()
	broken := inFile + "\nbasura\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(broken), 0o640); err != nil {
		t.Fatal(err)
	}
	q := base{lines: []string{inBase}}
	if _, _, err := l.Pending(ctx, q); err == nil {
		t.Fatal("se aceptó la lista rota")
	}
	n, aside, err := l.Rebuild(ctx, q)
	if err != nil || n != 1 || aside == "" {
		t.Fatalf("rehacer: %d %q %v", n, aside, err)
	}
	if b, err := os.ReadFile(aside); err != nil || string(b) != broken {
		t.Errorf("lo apartado: %q %v", b, err)
	}
	pending, halves, err := l.Pending(ctx, q)
	if err != nil || halves != 0 || len(pending) != 1 || pending[0].Line() != inFile {
		t.Fatalf("después: %v %d %v", pending, halves, err)
	}
	if n, aside, err := l.Rebuild(ctx, q); err != nil || n != 0 || aside != "" {
		t.Errorf("repetir: %d %q %v", n, aside, err)
	}
}

// Una escritura cortada se ignora, también pegada a la línea siguiente; lo que no se entiende, no.
func TestLineasAMediasYCorruptas(t *testing.T) {
	line := NewRow(Comment, uuid.New(), uuid.New()).Line()
	for cut := 1; cut < len(line); cut++ {
		for _, text := range []string{line + "\n" + line[:cut], line[:cut] + line + "\n", line[:cut] + "\n" + line + "\n", line + "\n" + line[:cut] + "\x00\x00"} {
			got, halves, err := Parse(text)
			if err != nil || len(got) == 0 || halves != 1 {
				t.Fatalf("cortada en %d: %q: %d %d %v", cut, text, len(got), halves, err)
			}
		}
	}
	for _, bad := range []string{
		"basura", line + "x", "2026-12-22T10:00:00Z otra-cosa " + uuid.NewString() + ";",
		"2026-12-22T10:00:00Z revision " + uuid.NewString() + ":" + uuid.NewString() + ":bod;",
		"2026-12-22T10:00:00Z comentario " + uuid.NewString() + ";", "2026-12-22T10:00:00Z comentario no:es;",
	} {
		if _, _, err := Parse(bad + "\n" + line + "\n"); err == nil {
			t.Errorf("se aceptó %q", bad)
		}
	}
}

// Salvar deja sin efecto el borrado que dice y los anteriores; uno posterior vuelve a mandar. restore.sh escribe la línea así.
func TestProyectosSalvados(t *testing.T) {
	p, otro := uuid.New(), uuid.New()
	line := func(format string, a ...any) string { return fmt.Sprintf(format, a...) + "\n" }
	text := line("2026-12-01T10:00:00Z proyecto %s:abc;", p) + line("2026-12-01T11:00:00Z proyecto %s;", otro) +
		line("2026-12-02T09:00:00Z proyecto-salvado %s:20261201100000:ana;", p)
	read := func(text string) []GoneProject {
		entries, _, err := Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		return Projects(entries)
	}
	got := read(text)
	if len(got) != 2 || got[0].Project != p || got[0].JigID != "abc" || got[0].KeptBy != "ana" || got[1].Project != otro || got[1].JigID != "" || got[1].KeptBy != "" {
		t.Fatalf("%+v", got)
	}
	// El orden de las líneas no importa («sort -u»), y borrarlo otra vez después manda.
	if got = read(line("2026-12-03T10:00:00Z proyecto %s:abc;", p) + text); got[0].Project != p || got[0].KeptBy != "" {
		t.Fatalf("borrado otra vez: %+v", got)
	}
	if bad := NewProjectGone(p, "no:vale;"); bad.JigID != "" {
		t.Errorf("identificador que rompe la línea: %q", bad.Line())
	}
}
