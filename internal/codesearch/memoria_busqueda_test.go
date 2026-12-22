package codesearch

// Lo que acota la memoria de una búsqueda (D92) sin cambiar lo que encuentra. Nada de aquí depende del reloj ni de PostgreSQL.

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/tope"
)

// memDB es un índice de juguete: todos los archivos son candidatos. Apunta lo que pide cada tanda de contenido.
type memDB struct {
	text    map[string]string
	mu      sync.Mutex
	batches []int // bytes de cada tanda pedida
}

func (d *memDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (d *memDB) QueryRow(context.Context, string, ...any) pgx.Row { return nil }
func (d *memDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	r := &memRows{i: -1}
	size := 0
	for _, h := range args[1].([]string) {
		if strings.HasPrefix(sql, "SELECT hash, coalesce") { // los que tienen fila: aquí, todos
			r.rows = append(r.rows, []string{h, ""})
		} else if strings.HasPrefix(sql, "SELECT hash, content") {
			r.rows = append(r.rows, []string{h, strings.Clone(d.text[h])}) // como pgx: una copia por petición
			size += len(d.text[h])
		} else {
			r.rows = append(r.rows, []string{h})
		}
	}
	if size > 0 {
		d.mu.Lock()
		d.batches = append(d.batches, size)
		d.mu.Unlock()
	}
	return r, nil
}

type memRows struct {
	rows [][]string
	i    int
}

func (r *memRows) Close()                                       {}
func (r *memRows) Err() error                                   { return nil }
func (r *memRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *memRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *memRows) Next() bool                                   { r.i++; return r.i < len(r.rows) }
func (r *memRows) Values() ([]any, error)                       { return nil, nil }
func (r *memRows) RawValues() [][]byte                          { return nil }
func (r *memRows) Conn() *pgx.Conn                              { return nil }
func (r *memRows) TypeMap() *pgtype.Map                         { return nil }
func (r *memRows) Scan(dest ...any) error {
	for i, d := range dest {
		*(d.(*string)) = r.rows[r.i][i]
	}
	return nil
}

func corpus(name string, n int, gen func(i int) string) (*memDB, []File, int) {
	d := &memDB{text: map[string]string{}}
	var files []File
	total := 0
	for i := range n {
		h := fmt.Sprintf("%s%03d", name, i)
		d.text[h] = gen(i)
		total += len(d.text[h])
		files = append(files, File{Path: h + ".go", Hash: h, Size: int64(len(d.text[h]))})
	}
	return d, files, total
}

// findBySplit es la búsqueda en un archivo tal como era antes de D92 (partiendo el texto en líneas y guardando todos los tramos):
// la referencia con la que las búsquedas normales tienen que dar lo mismo.
func findBySplit(m *Matcher, content string, ctx int) *Found {
	lines := strings.Split(Normalize(content), "\n")
	f := &Found{}
	hits := map[int][][2]int{}
	var order []int
	for i, ln := range lines {
		if ln == "" {
			continue
		}
		locs, _, cut := lineSpans(m, ln)
		f.Capped = f.Capped || cut
		var spans [][2]int
		for _, l := range locs {
			if l[1] > l[0] {
				spans = append(spans, [2]int{l[0], l[1]})
			}
		}
		if len(spans) == 0 {
			continue
		}
		f.Matches++
		f.Total += len(spans)
		if len(order) >= MaxLinesPerFile {
			f.Capped = true
			continue
		}
		f.Trimmed = f.Trimmed || len(spans) > MaxKeptSpans
		order = append(order, i)
		hits[i] = spans
	}
	if len(order) == 0 {
		return nil
	}
	var cur Block
	last := -1
	emit := func(i int, isHit bool) {
		var spans [][2]int
		if isHit {
			spans = hits[i]
		}
		ln := clip(lines[i], spans)
		ln.N, ln.Hit = i+1, isHit
		cur = append(cur, ln)
		last = i
	}
	for _, h := range order {
		from := max(h-ctx, 0)
		if last >= 0 && from > last+1 {
			f.Blocks, cur = append(f.Blocks, cur), nil
		}
		for i := max(from, last+1); i < h; i++ {
			emit(i, false)
		}
		emit(h, true)
		for i := h + 1; i <= min(h+ctx, len(lines)-1); i++ {
			if _, hit := hits[i]; hit {
				break
			}
			emit(i, false)
		}
	}
	if len(cur) > 0 {
		f.Blocks = append(f.Blocks, cur)
	}
	return f
}

// randomText: líneas cortas y largas, vacías, con \r, acentos y sin salto final; menos de 32 aciertos por línea de los patrones
// de la prueba salvo en las largas.
func randomText(r *rand.Rand) string {
	words := []string{"func", "aguja", "x", "ñandú", "TODO", "(", ")", "  ", "中文", "ab", "-"}
	var b strings.Builder
	for range r.Intn(120) {
		switch r.Intn(12) {
		case 0: // vacía
		case 1:
			b.WriteString(strings.Repeat("z", 100+r.Intn(900)) + " aguja " + strings.Repeat("w", r.Intn(900)))
		default:
			for range r.Intn(8) {
				b.WriteString(words[r.Intn(len(words))])
			}
		}
		b.WriteString([]string{"\n", "\n", "\n", "\r\n", "\r"}[r.Intn(5)])
	}
	if r.Intn(2) == 0 {
		b.WriteString("aguja final")
	}
	return b.String()
}

var samePatterns = []Options{
	{Pattern: "aguja"}, {Pattern: "x", Word: true}, {Pattern: "ñandú", CaseSensitive: true}, {Pattern: `^func`, Regex: true},
	{Pattern: `aguja$`, Regex: true}, {Pattern: `\(\)|TODO`, Regex: true}, {Pattern: `z+ aguja`, Regex: true}, {Pattern: `a*`, Regex: true},
}

func TestFindSameAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(92))
	for range 400 {
		text := randomText(r)
		for _, o := range samePatterns {
			m, err := Compile(o)
			if err != nil {
				t.Fatal(err)
			}
			for ctx := range 4 {
				got, want := Find(m, text, ctx), findBySplit(m, text, ctx)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%q con %d de contexto sobre %q:\n%+v\nesperaba\n%+v", o.Pattern, ctx, text, got, want)
				}
			}
		}
	}
}

// De una línea se marcan como mucho MaxKeptSpans coincidencias; se cuentan todas.
func TestKeptSpansAreCapped(t *testing.T) {
	m, err := Compile(Options{Pattern: "a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{MaxKeptSpans, MaxKeptSpans + 1, 99, 5000} {
		f := Find(m, strings.Repeat("a", n), 0)
		kept := min(len(f.Blocks[0][0].Spans), MaxKeptSpans)
		if len(f.Blocks[0][0].Spans) != kept || f.Total != min(n, maxSpansPerLine) {
			t.Errorf("%d aes: %d marcas, total %d", n, len(f.Blocks[0][0].Spans), f.Total)
		}
	}
}

// Search da lo mismo que recorrer los archivos uno a uno hasta el tope, pide el contenido en tandas de batchBytes como mucho y,
// con el tope cubierto, no pide más.
func TestSearchSameResultsInSmallBatches(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	big := strings.Repeat(strings.Repeat("#", 99)+"\n", MaxIndexBytes/100)
	trees := map[string]struct {
		n   int
		gen func(int) string
	}{
		"al azar": {40, func(int) string { return randomText(r) }},
		// Pocos: cada patrón los recorre enteros y en una máquina cargada el plazo de Search recortaría el resultado.
		"grandes":        {12, func(i int) string { return big + fmt.Sprintf("aguja %d\n", i) }},
		"todo acierta":   {40, func(int) string { return strings.Repeat("aguja x\n", 700) }},
		"pocos aciertos": {40, func(i int) string { return fmt.Sprintf("func f%d\naguja\n", i) }},
	}
	for name, tree := range trees {
		db, files, total := corpus("t", tree.n, tree.gen)
		for _, o := range samePatterns {
			m, err := Compile(o)
			if err != nil {
				t.Fatal(err)
			}
			var want []FileResult
			lines, cut := 0, false
			for _, f := range files {
				found := findBySplit(m, db.text[f.Hash], 2)
				if found == nil {
					continue
				}
				want = append(want, FileResult{File: f, Found: found})
				if lines += found.Matches; lines >= DefaultMaxMatches {
					cut = true
					break
				}
			}
			db.batches = nil
			res, err := Search(context.Background(), db, Request{Files: files, Matcher: m, Context: 2})
			if err != nil {
				t.Fatal(err)
			}
			if res.Slow {
				t.Fatalf("%s %q: se cortó por plazo o trabajo", name, o.Pattern)
			}
			// Las marcas de las líneas largas y densas se comparan ya recortadas.
			for _, fr := range want {
				for _, bl := range fr.Found.Blocks {
					for i := range bl {
						bl[i].Spans = bl[i].Spans[:min(len(bl[i].Spans), MaxKeptSpans)]
					}
				}
			}
			if res.Lines != lines || res.Cut != cut || !reflect.DeepEqual(res.Files, want) {
				t.Fatalf("%s %q: %d líneas en %d archivos (cortada %v), esperaba %d en %d (%v)", name, o.Pattern, res.Lines, len(res.Files), res.Cut, lines, len(want), cut)
			}
			read := 0
			for _, b := range db.batches {
				read += b
				if b > batchBytes {
					t.Errorf("%s: una tanda de %d bytes", name, b)
				}
			}
			if cut && total > 2*batchBytes && read > batchBytes {
				t.Errorf("%s %q: con el tope cubierto leyó %d de %d bytes", name, o.Pattern, read, total)
			}
		}
	}
}

// No corren a la vez más búsquedas de las que caben en MemoryAll ni en lo que el reparto da a las peticiones, por muchas personas
// que busquen.
func TestSearchesFitInTheirMemory(t *testing.T) {
	old := searchSlots
	defer func() { searchSlots = old }()
	searchSlots = nil
	n := 0
	for range 64 {
		release, ok := slots().TryAcquire(member(uuid.New()))
		if !ok {
			break
		}
		defer release()
		n++
	}
	if want := slotsFor(tope.Heavy.Max()); n != want || n*MemoryPerSearch > MemoryAll {
		t.Errorf("%d búsquedas a la vez, esperaba %d", n, want)
	}
	for _, k := range []struct {
		room int64
		want int
	}{{1 << 40, 3}, {150 << 20, 3}, {144 << 20, 3}, {100 << 20, 2}, {1 << 20, 1}} {
		if got := slotsFor(k.room); got != min(k.want, tope.Half()) {
			t.Errorf("con %d MiB para las peticiones, %d huecos; esperaba %d", k.room>>20, got, k.want)
		}
	}
}

// Un archivo del que jigd no dio huella no se indexa nunca: se cuenta entre los omitidos, no como resultado parcial.
func TestSearchDoesNotCountFilesWithoutHash(t *testing.T) {
	db, files, _ := corpus("h", 2, func(int) string { return "aguja\n" })
	m, err := Compile(Options{Pattern: "aguja"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Search(context.Background(), db, Request{Files: append(files, File{Path: "sin.go"}), Matcher: m})
	if err != nil || res.Unindexed != 0 || len(res.Files) != 2 {
		t.Errorf("%d sin buscar y %d con resultado: %v", res.Unindexed, len(res.Files), err)
	}
}

// Un pánico al buscar en un archivo no tumba el proceso ni pasa por resultado completo: se cuenta en Broken.
func TestSearchCountsBrokenFiles(t *testing.T) {
	db, files, _ := corpus("roto", 3, func(int) string { return "aguja\n" })
	res, err := Search(context.Background(), db, Request{Files: files, Matcher: &Matcher{cost: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Broken != len(files) || len(res.Files) != 0 {
		t.Errorf("%d rotos y %d con resultado; esperaba %d y 0", res.Broken, len(res.Files), len(files))
	}
}

// countDB apunta la consulta con más huellas.
type countDB struct {
	*memDB
	most int
}

func (d *countDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	d.mu.Lock()
	d.most = max(d.most, len(args[1].([]string)))
	d.mu.Unlock()
	return d.memDB.Query(ctx, sql, args...)
}

// Con muchos archivos no se preparan todas las huellas de una vez (su memoria crece con el árbol), y se busca en todos.
func TestSearchPreselectsInSlices(t *testing.T) {
	n := 2*filesChunk + 5
	d, files, _ := corpus("t", n, func(i int) string {
		if i == n-1 {
			return "aguja\n"
		}
		return "nada\n"
	})
	all, noise, err := Select(context.Background(), Filters{}, files)
	if err != nil || noise != 0 || len(all) != n || &all[0] != &files[0] {
		t.Fatalf("sin nada fuera Select copió o perdió archivos: %d, %d, %v", len(all), noise, err)
	}
	some, noise, err := Select(context.Background(), Filters{}, []File{{Path: "a.go"}, {Path: "go.sum"}, {Path: "b.go"}})
	if err != nil || noise != 1 || len(some) != 2 || some[0].Path != "a.go" || some[1].Path != "b.go" {
		t.Fatalf("con ruido: %+v, %d, %v", some, noise, err)
	}
	m, err := Compile(Options{Pattern: "aguja"})
	if err != nil {
		t.Fatal(err)
	}
	db := &countDB{memDB: d}
	res, err := Search(context.Background(), db, Request{Project: uuid.New(), Files: all, Matcher: m})
	if err != nil {
		t.Fatal(err)
	}
	if res.Slow || len(res.Files) != 1 || res.Files[0].Path != files[n-1].Path || res.Candidates != n || res.Unindexed != 0 {
		t.Fatalf("cortada %v, %d archivos, %d candidatos, %d sin índice", res.Slow, len(res.Files), res.Candidates, res.Unindexed)
	}
	if db.most > filesChunk {
		t.Errorf("una consulta llevó %d huellas, de %d como mucho", db.most, filesChunk)
	}
}
