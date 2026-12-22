package issueload_test

// Cuánto cuesta un archivo en el tope: memoria, disco y tiempo de recibirlo, comprobarlo y meterlo, de volver a exportar el
// proyecto y de meter ese archivo en otro. Se salta por omisión. Se corre a mano, con un PostgreSQL configurado como el del servidor:
//
//	JIGHUB_MEDIR=1 JIGHUB_MEDIR_ESCALA=0.5 JIGHUB_TEST_DATABASE_URL=… GOMEMLIMIT=350MiB \
//	  go test ./internal/issueload -run TestMedirTope -v -timeout 8m
//
// Entero (sin ESCALA) pasa de 20 minutos en dos núcleos: en una máquina compartida, solo con la cola vacía y -timeout 30m.
// JIGHUB_MEDIR_ESCALA (0 a 1) achica el archivo; JIGHUB_MEDIR_PINTOR es el binario de jighub que lee el markdown aparte, como en
// el servidor (sin él se lee en el proceso de la prueba). Los temporales van a TMPDIR.

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"io"
	"io/fs"
	"math/rand/v2"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/pintor"
	"jighub/internal/store"
	"jighub/internal/web"
)

// bodyBytes es el texto de cada comentario: con los topes de líneas llenos, deja el archivo cerca del tope descomprimido.
const bodyBytes = 4500

func TestMedirTope(t *testing.T) {
	if os.Getenv("JIGHUB_MEDIR") == "" {
		t.Skip("sin JIGHUB_MEDIR")
	}
	scale := 1.0
	if v := os.Getenv("JIGHUB_MEDIR_ESCALA"); v != "" {
		var err error
		if scale, err = strconv.ParseFloat(v, 64); err != nil {
			t.Fatal(err)
		}
	}
	if exe := os.Getenv("JIGHUB_MEDIR_PINTOR"); exe != "" {
		p := pintor.Start(exe, "pintar")
		pintor.Install(p)
		t.Cleanup(func() { pintor.Install(nil); p.Close() })
	}
	e := setup(t)
	ctx := context.Background()
	e.svc.Conv.Meter = &accounts.TextLimit{}
	watched = e.svc.Dir
	// Los dos proyectos tienen el mismo tronco: así los enlaces a cambios entran, que es lo más que puede pasar.
	trunk := func(p store.Project) {
		if _, err := e.pool.Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			SELECT $1, g, g - 1, 'land', 'agente', 'motivo', 'tarea', 'carpeta', 1, false, '2024-01-01T00:00:00Z'::timestamptz + g * interval '1 second'
			FROM generate_series(1, $2::int) g`, p.ID, scaled(issuefile.DefaultLimits.Changes, scale)); err != nil {
			t.Fatal(err)
		}
	}
	to := e.another(t, "destino")
	trunk(e.proj)
	trunk(to)

	source := filepath.Join(t.TempDir(), "origen.zip")
	generate(t, source, scale)
	describe(t, "origen", source)

	load := func(tag string, p store.Project, path string) {
		var id uuid.UUID
		phase(t, "recibir "+tag, func(ctx context.Context) {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			row, err := e.svc.Receive(ctx, p, e.ana, bufio.NewReader(f), "")
			if err != nil {
				t.Fatal(err)
			}
			id = row.ID
		})
		phase(t, "comprobar "+tag, func(ctx context.Context) {
			if err := e.svc.Run(ctx, id); err != nil {
				t.Fatal(err)
			}
			if row := e.row(t, id); row.State != "checked" {
				t.Fatalf("quedó %s: %s", row.State, row.Error)
			}
		})
		if err := e.svc.Confirm(ctx, p, e.ana, id, ""); err != nil {
			t.Fatal(err)
		}
		phase(t, "meter "+tag, func(ctx context.Context) {
			if err := e.svc.Run(ctx, id); err != nil {
				t.Fatal(err)
			}
			if row := e.row(t, id); row.State != "done" {
				t.Fatalf("quedó %s: %s", row.State, row.Error)
			}
		})
		var size, temp int64
		if err := e.pool.QueryRow(ctx, "SELECT pg_database_size(current_database()), temp_bytes FROM pg_stat_database WHERE datname = current_database()").Scan(&size, &temp); err != nil {
			t.Fatal(err)
		}
		t.Logf("base: %d MiB; temporales de PostgreSQL acumulados: %d MiB", size>>20, temp>>20)
		// En el servidor lo hace autovacuum; aquí se pide para no depender de cuándo llegue.
		if _, err := e.pool.Exec(ctx, "ANALYZE"); err != nil {
			t.Fatal(err)
		}
	}
	load("1", e.proj, source)

	ex, _ := e.exporter()
	var ready store.IssueExport
	phase(t, "exportar", func(ctx context.Context) {
		row, err := ex.Request(ctx, e.proj, e.ana, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := ex.Run(ctx, row.ID); err != nil {
			t.Fatal(err)
		}
		if ready, err = e.q.GetIssueExport(ctx, row.ID); err != nil {
			t.Fatal(err)
		}
		if ready.State != "ready" {
			t.Fatalf("la exportación no salió: %s: %s", ready.State, ready.Error)
		}
	})
	exported := filepath.Join(t.TempDir(), "exportado.zip")
	e.download(t, ready, exported)
	describe(t, "exportado", exported)
	load("2", to, exported)
	if err := os.Remove(exported); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"issues", "conv_comments", "conv_events", "label_applications", "issue_blocks", "issue_land_links"} {
		sql := "SELECT count(*) FROM " + table + " WHERE project_id = $1"
		if table == "issue_blocks" {
			sql = "SELECT count(*) FROM issue_blocks b JOIN issues i ON i.id = b.blocked_id WHERE i.project_id = $1"
		}
		var a, b int
		if err := e.pool.QueryRow(ctx, sql, e.proj.ID).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if err := e.pool.QueryRow(ctx, sql, to.ID).Scan(&b); err != nil {
			t.Fatal(err)
		}
		t.Logf("%-18s origen %7d  destino %7d", table, a, b)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE issue_exports SET expires_at = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if err := ex.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("disco de importar y exportar tras caducar y barrer: %d bytes", diskUse())
}

// download pide el archivo por HTTP, por la ruta de «Descargar», a un servidor web sobre la misma base y la misma carpeta, y lo
// guarda en path. Comprueba el nombre, el tamaño y que es byte por byte el que se preparó.
func (e *env) download(t *testing.T, row store.IssueExport, path string) {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", DataDir: e.svc.Dir}
	srv, err := web.New(ctx, cfg, e.pool, jigd.New(filepath.Join(t.TempDir(), "no-hay.sock")))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	token := "medida-" + e.ana.ID.String()
	sum := sha256.Sum256([]byte(token))
	if _, err := e.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, confirmed_at, confirmed_method) VALUES ($1, $2, now() + interval '1 day', now(), 'recuperacion')`, sum[:], e.ana.ID); err != nil {
		t.Fatal(err)
	}
	prepared := digest(t, filepath.Join(e.svc.Dir, "exportaciones", row.ID.String()+".zip"))
	phase(t, "descargar", func(ctx context.Context) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/equipo/"+e.proj.Slug+"/issues/exportar/run/"+row.ID.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "localhost:8080"
		req.Header.Set("Accept-Encoding", "gzip, br") // como un navegador: un zip no se vuelve a comprimir
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		n, err := io.Copy(out, res.Body)
		if err != nil {
			t.Fatal(err)
		}
		kind, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
		if res.StatusCode != http.StatusOK || err != nil || kind != "attachment" || res.Header.Get("Content-Type") != "application/zip" {
			t.Fatalf("descargar: %d %v", res.StatusCode, res.Header)
		}
		want := "issues-equipo-" + e.proj.Slug + "-" + row.CreatedAt.Time.UTC().Format("20060102-1504") + ".zip"
		if params["filename"] != want || n != row.Bytes || res.ContentLength != row.Bytes || res.Header.Get("Content-Encoding") != "" {
			t.Fatalf("nombre %q (quería %q), %d bytes, Content-Length %d, preparado %d, codificación %q",
				params["filename"], want, n, res.ContentLength, row.Bytes, res.Header.Get("Content-Encoding"))
		}
		t.Logf("descargado %s: %d bytes, Content-Disposition %q", params["filename"], n, res.Header.Get("Content-Disposition"))
	})
	if got := digest(t, path); got != prepared {
		t.Fatal("lo descargado no es lo que se preparó")
	}
}

func digest(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return [sha256.Size]byte(h.Sum(nil))
}

// describe apunta lo que ocupa un archivo, comprimido y sin comprimir.
func describe(t *testing.T, name, path string) {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var plain uint64
	for _, f := range zr.File {
		plain += f.UncompressedSize64
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d MiB comprimido, %d MiB descomprimido", name, st.Size()>>20, plain>>20)
}

// watched es la carpeta de datos cuyo tamaño se vigila en cada fase.
var watched string

// diskUse suma lo que ocupan las carpetas de importar y exportar bajo watched.
func diskUse() (sum int64) {
	for _, dir := range []string{"importaciones-issues", "exportaciones"} {
		_ = filepath.WalkDir(filepath.Join(watched, dir), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if info, err := d.Info(); err == nil {
					sum += info.Size()
				}
			}
			return nil
		})
	}
	return sum
}

func scaled(n int, scale float64) int { return max(int(float64(n)*scale), 1) }

// phase corre f con el plazo de un trabajo de la cola y apunta cuánto tardó y la memoria más alta mientras tanto.
func phase(t *testing.T, name string, f func(ctx context.Context)) {
	t.Helper()
	// VmHWM es el máximo desde el arranque; escribir 5 lo pone a cero (solo Linux).
	_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
	stop, done := make(chan struct{}), make(chan struct{})
	var heap, total, rss, children uint64
	var disk int64
	go func() {
		defer close(done)
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for i := 0; ; i++ {
			metrics.Read(s)
			heap, total = max(heap, s[0].Value.Uint64()), max(total, s[1].Value.Uint64()-s[2].Value.Uint64())
			rss = max(rss, status(os.Getpid(), "VmRSS:"))
			if i%10 == 0 {
				children, disk = max(children, childrenRSS()), max(disk, diskUse())
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	start := time.Now()
	f(ctx)
	took := time.Since(start)
	close(stop)
	<-done
	t.Logf("%-12s %8s  heap %4d MiB  runtime %4d MiB  RSS %4d MiB (VmHWM %4d)  hijos %4d MiB  disco: pico %4d MiB, al acabar %4d MiB",
		name, took.Round(time.Millisecond*100), heap>>20, total>>20, rss>>20, status(os.Getpid(), "VmHWM:")>>20, children>>20,
		max(disk, diskUse())>>20, diskUse()>>20)
}

// status lee una línea en kB de /proc/<pid>/status, en bytes; 0 donde no hay /proc.
func status(pid int, key string) uint64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for l := range strings.Lines(string(b)) {
		if rest, ok := strings.CutPrefix(l, key); ok {
			n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return n << 10
		}
	}
	return 0
}

// childrenRSS suma la memoria residente de los procesos hijos (los que leen el markdown).
func childrenRSS() uint64 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var sum uint64
	for _, d := range entries {
		pid, err := strconv.Atoi(d.Name())
		if err == nil && status(pid, "PPid:")>>10 == uint64(os.Getpid()) {
			sum += status(pid, "VmRSS:")
		}
	}
	return sum
}

// generate escribe un archivo con todos los topes llenos (por scale).
func generate(t *testing.T, path string, scale float64) {
	t.Helper()
	max := issuefile.DefaultLimits
	issuesN, comments, events, changes := scaled(max.Issues, scale), scaled(max.Comments, scale), scaled(max.Events, scale), scaled(max.Changes, scale)
	stones, tags := scaled(max.Milestones, scale), scaled(max.Labels, scale)

	rng := rand.New(rand.NewPCG(1, 2))
	words := make([]string, 350)
	for i := range words {
		b := make([]byte, 3+rng.IntN(8))
		for j := range b {
			b[j] = byte('a' + rng.IntN(26))
		}
		words[i] = string(b)
	}
	zipf := rand.NewZipf(rng, 1.1, 4, uint64(len(words)-1))
	text := func(n int) string {
		var b strings.Builder
		b.Grow(n + 16)
		for line := 0; b.Len() < n; line++ {
			b.WriteString(words[zipf.Uint64()])
			if line%14 == 13 {
				b.WriteString(".\n\n")
			} else {
				b.WriteByte(' ')
			}
		}
		return b.String()[:n]
	}

	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	w := issuefile.NewWriter(out, max)
	entry := func(name string) {
		if err := w.Entry(name); err != nil {
			t.Fatal(err)
		}
	}
	put := func(v any) {
		if err := w.Line(v); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	person := func(i int) issuefile.Actor {
		return issuefile.Actor{Name: "persona-" + strconv.Itoa(i%300), Kind: "user"}
	}
	tag := func(i int) string { return "etiqueta-" + strconv.Itoa(i%tags) }
	stone := func(i int) string { return "Hito " + strconv.Itoa(i%stones) }

	entry(issuefile.LabelsName)
	for i := range tags {
		put(issuefile.Label{Name: tag(i), Color: "336699", Description: text(60)})
	}
	entry(issuefile.MilestonesName)
	for i := range stones {
		put(issuefile.Milestone{Title: stone(i), Description: text(200), State: "open", CreatedBy: "persona-1", CreatedAt: at})
	}
	entry(issuefile.IssuesName)
	for n := 1; n <= issuesN; n++ {
		i := issuefile.Issue{Number: n, Title: text(80), Kind: "issue", State: "open", Status: "todo", Author: person(n),
			Assignees: []issuefile.Actor{person(n + 1), person(n + 2)}, Milestone: stone(n), CreatedAt: at, UpdatedAt: at}
		for k := range 4 {
			i.Labels = append(i.Labels, tag(n+k))
			i.Changes = append(i.Changes, issuefile.Link{Tx: int64((n*4+k)%changes + 1), Rel: "refs", State: "skipped"})
			if n > 4 {
				i.BlockedBy = append(i.BlockedBy, n-1-k)
			}
		}
		if n%8 != 1 {
			i.Parent = n - (n-1)%8
		}
		if n%3 == 0 {
			i.State, i.CloseReason, i.ClosedAt, i.ClosedBy, i.ClosedByTx = "closed", issues.Resolved, &at, "persona-2", int64(n%changes+1)
		}
		put(i)
	}
	entry(issuefile.CommentsName)
	total := 0
	for n := 1; n <= issuesN; n++ {
		// Los comentarios se reparten: la descripción y los que le toquen, con respuestas a un hilo.
		mine := comments*n/issuesN - total
		total += mine
		root := ""
		for k := range mine {
			author := person(n + k)
			c := issuefile.Comment{ID: strconv.Itoa(n) + "-" + strconv.Itoa(k), Issue: n, Role: "comment", Author: &author, CreatedAt: at.Add(time.Duration(k) * time.Minute)}
			switch {
			case k == 0:
				c.Role = "description"
			case k == 1:
				root = c.ID
			default:
				c.Thread = root
			}
			// Cada texto lleva referencias: es lo que obliga a leer su markdown.
			head := "Ver #" + strconv.Itoa(1+(n+k)%issuesN) + ", @" + person(k).Name + " y @" + strconv.Itoa(1+n%changes) + ".\n\n```\nx := 1 // #2\n```\n\n"
			c.Body = head + text(bodyBytes-len(head))
			if k%10 == 0 {
				c.Reactions = []issuefile.Reaction{{Emoji: "👍", Count: 3, Who: []string{"persona-1", "persona-2", "persona-3"}}}
			}
			put(c)
		}
	}
	entry(issuefile.EventsName)
	total = 0
	for n := 1; n <= issuesN; n++ {
		mine := events*n/issuesN - total
		total += mine
		for k := range mine {
			v := issuefile.Event{Issue: n, Kind: "labeled", Actor: person(k), At: at.Add(time.Duration(k) * time.Minute), Data: map[string]any{"label": tag(n + k), "color": "336699"}}
			if k%2 == 1 {
				v.Kind, v.Data = "renamed", map[string]any{"from": text(60), "to": text(60)}
			}
			put(v)
		}
	}
	entry(issuefile.ChangesName)
	landed := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for tx := 1; tx <= changes; tx++ {
		put(issuefile.Change{Tx: int64(tx), Mark: issuefile.ChangeMark(int64(tx), "land", "agente", landed.Add(time.Duration(tx)*time.Second))})
	}
	if err := w.Close(issuefile.Manifest{Format: issuefile.Format, Version: issuefile.Version, CreatedAt: at, ExportedBy: "ana", LastNumber: issuesN,
		Source: issuefile.Source{URL: "https://viejo.ejemplo", Org: "equipo", Project: "nuevo"}}); err != nil {
		t.Fatal(err)
	}
}
