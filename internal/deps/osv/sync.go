package osv

// Descarga e ingestión. Lo único que sale de la instalación es la petición de <url>/<ecosistema>/all.zip.
//
// El zip es entrada ajena: tiene topes de bytes descargados, de entradas, de directorio, por entrada, descomprimidos y de filas;
// va a un archivo temporal ya borrado (solo queda el descriptor), se lee entrada a entrada (zipparts.go) y nunca se extrae
// ninguna ruta suya.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/netguard"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// DefaultURL es de donde se descarga si no se fija JIGHUB_OSV_URL.
const DefaultURL = "https://osv-vulnerabilities.storage.googleapis.com"

const (
	defaultMaxBytes = 1 << 30
	// defaultDBMaxBytes es cuánto pueden ocupar en disco las tablas de OSV. La base puede estar en otro disco, que desde aquí no
	// se ve, y llenarlo tumba PostgreSQL entero.
	defaultDBMaxBytes = 2 << 30
	// syncMemory es lo que se aparta en tope.Heavy mientras se ingiere: un tramo del directorio del zip, una entrada grande,
	// una tanda de filas y las claves de todo lo que trae. Tiene que caber con el presupuesto mínimo (tope.MinTotal): si no,
	// en un servicio pequeño no se descarga ningún ecosistema.
	syncMemory      = 64 << 20
	downloadTimeout = 15 * time.Minute
	// unusedMargin es cuánto se conserva un ecosistema que ya no usa nadie, contado desde su última descarga (mientras se
	// usa se renueva cada día).
	unusedMargin = 7 * 24 * time.Hour
	// minFree es lo que tiene que quedar libre, además de la descarga, para escribirla: la ingesta hace crecer la base y su
	// registro de escritura (medido: hasta 1,3 GB con la base completa) y, sin sitio para él, PostgreSQL se cae entero.
	minFree = 2 << 30
)

type limits struct {
	entries     int   // entradas del zip
	dirBytes    int64 // su directorio entero
	entryBytes  int64 // una entrada descomprimida
	unzipped    int64 // todas descomprimidas
	rows        int   // filas distintas: acota las claves que se guardan
	partEntries int   // entradas del directorio que se tienen a la vez; menos de 65535
	partBytes   int
	batchRows   int
	batchBytes  int64
	stalePage   int // filas guardadas que se miran a la vez al quitar lo que sobra
}

// Config es de dónde se descarga y cuánto disco se le deja.
type Config struct {
	URL string // vacío: DefaultURL
	// MaxBytes (JIGHUB_OSV_MAX_MB) es el tope de cada descarga y de lo que ocupan las filas de todos los ecosistemas juntos.
	MaxBytes int64
	Dir      string // donde esperan las descargas; vacío: la carpeta temporal del sistema
	// DBMaxBytes (JIGHUB_OSV_DB_MAX_MB) es cuánto pueden ocupar las tablas de OSV en la base; 0: 2 GiB.
	DBMaxBytes int64
}

// Syncer descarga la base de OSV y la guarda.
type Syncer struct {
	pool   *pgxpool.Pool
	url    string
	max    int64
	dbMax  int64
	dir    string
	client *http.Client
	lim    limits
	free   func(dir string) (int64, error) // lo libre donde se descarga
}

// NewSyncer arma el que descarga. Las tablas son globales: sirve el pool de la aplicación en cualquier modo.
func NewSyncer(pool *pgxpool.Pool, cfg Config) *Syncer {
	s := &Syncer{pool: pool, url: strings.TrimRight(cfg.URL, "/"), max: cfg.MaxBytes, dbMax: cfg.DBMaxBytes, dir: cfg.Dir, free: freeBytes}
	if s.url == "" {
		s.url = DefaultURL
	}
	if s.max <= 0 {
		s.max = defaultMaxBytes
	}
	if s.dbMax <= 0 {
		s.dbMax = defaultDBMaxBytes
	}
	s.lim = limits{entries: 700_000, dirBytes: 64 << 20, entryBytes: 16 << 20, unzipped: 8 * min(s.max, math.MaxInt64/8),
		rows: 1_000_000, partEntries: 2000, partBytes: 1 << 20, batchRows: 2000, batchBytes: 4 << 20, stalePage: 5000}
	// Una dirección puesta por quien administra puede ser un espejo de la red interna; la de fábrica, no. En los dos casos una
	// redirección a otra máquina o de https a http no se sigue (netguard).
	s.client = netguard.NewClient(netguard.Options{AllowPrivate: s.url != DefaultURL, Timeout: downloadTimeout, MaxRedirects: 3})
	return s
}

// SyncStale pone al día los ecosistemas que usa algún proyecto, más los de want, cuya última descarga buena falta o tiene
// más de maxAge; y quita los que nadie usa desde hace unusedMargin. Devuelve los que no estaban, o ya no valían (Current), y
// ahora sí. El que falla no
// frena a los demás y conserva lo que tenía. ctx tiene que ver todas las organizaciones.
func (s *Syncer) SyncStale(ctx context.Context, maxAge time.Duration, want []string) (added []string, err error) {
	done, err := New(store.New(s.pool)).Synced(ctx)
	if err != nil {
		return nil, err
	}
	used, err := store.New(s.pool).ListOSVUsed(ctx)
	if err != nil {
		return nil, err
	}
	used = append(used, want...)
	failing, err := New(store.New(s.pool)).Failures(ctx)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, eco := range Ecosystems() {
		at, have := done[eco]
		if !slices.Contains(used, eco) {
			if slices.ContainsFunc(failing, func(f Failure) bool { return f.Ecosystem == eco }) { // ya no lo pide nadie
				if err := store.New(s.pool).DeleteOSVFailure(ctx, eco); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", eco, err))
				}
			}
			if have && time.Since(at) >= unusedMargin {
				if err := s.drop(ctx, eco); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", eco, err))
				}
			}
			continue
		}
		if have && time.Since(at) < maxAge {
			continue
		}
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if err := s.Sync(ctx, eco); err != nil {
			slog.Warn("osv: no se pudo poner al día; queda lo anterior", "ecosistema", eco, "error", err)
			s.fail(ctx, eco, err)
			errs = append(errs, fmt.Errorf("%s: %w", eco, err))
		} else if !have || !Current(at) {
			added = append(added, eco)
		}
	}
	return added, errors.Join(errs...)
}

// drop quita lo guardado de un ecosistema que nadie usa. Se vuelve a mirar con la transacción tomada: un proyecto puede
// haberlo estrenado mientras tanto.
func (s *Syncer) drop(ctx context.Context, ecosystem string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockOSVEcosystem(ctx, ecosystem); err != nil {
		return err
	}
	used, err := q.ListOSVUsed(ctx)
	if err != nil || slices.Contains(used, ecosystem) {
		return err
	}
	if err := q.DeleteOSVEcosystem(ctx, ecosystem); err != nil {
		return err
	}
	if err := q.DeleteOSVSync(ctx, ecosystem); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	slog.Info("osv: ecosistema quitado: nadie lo usa", "ecosistema", ecosystem)
	return nil
}

// Sync descarga un ecosistema y deja lo guardado igual que la descarga, en una sola transacción: o entra entero o no cambia
// nada. Solo se escriben las filas que cambiaron.
func (s *Syncer) Sync(ctx context.Context, ecosystem string) error {
	budget, err := s.budget(ctx, ecosystem)
	if err != nil {
		return err
	}
	if err := s.fits(ctx, store.New(s.pool)); err != nil {
		return err
	}
	f, size, err := s.download(ctx, ecosystem)
	if err != nil {
		return err
	}
	defer f.Close()
	release, err := tope.Heavy.Lend(ctx, syncMemory) // ya sin la red de por medio y antes de abrir la transacción
	if err != nil {
		return err
	}
	defer release()
	n, err := s.ingest(ctx, ecosystem, f, size, budget)
	if err != nil {
		return err
	}
	slog.Info("osv: ecosistema al día", "ecosistema", ecosystem, "filas", n, "descarga_mb", size>>20)
	return nil
}

// budget es lo que le queda a ecosystem del tope de disco, descontado lo que ocupan los demás.
func (s *Syncer) budget(ctx context.Context, ecosystem string) (int64, error) {
	rows, err := store.New(s.pool).ListOSVSync(ctx)
	if err != nil {
		return 0, err
	}
	left := s.max
	for _, r := range rows {
		if r.Ecosystem != ecosystem {
			left -= r.Bytes
		}
	}
	if left <= 0 {
		return 0, fmt.Errorf("lo guardado ya llena el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20) // idioma: no
	}
	return left, nil
}

// fits dice si las tablas de OSV siguen por debajo de su tope en la base.
func (s *Syncer) fits(ctx context.Context, q *store.Queries) error {
	size, err := q.OSVTableBytes(ctx)
	if err != nil {
		return err
	}
	if size >= s.dbMax {
		return fmt.Errorf("las tablas de OSV ocupan %d MB y el tope es %d MB (JIGHUB_OSV_DB_MAX_MB; VACUUM FULL osv_affected recupera lo que quede sin usar)", // idioma: no
			size>>20, s.dbMax>>20)
	}
	return nil
}

// download deja el zip en un archivo temporal que ya no tiene nombre: al cerrarlo, o si el proceso muere, se libera solo.
func (s *Syncer) download(ctx context.Context, ecosystem string) (*os.File, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/"+ecosystem+"/all.zip", nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "jighub")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("la descarga contestó %d", resp.StatusCode) // idioma: no
	}
	tooBig := fmt.Errorf("la descarga pasa el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20) // idioma: no
	if resp.ContentLength > s.max {
		return nil, 0, tooBig
	}
	if s.dir != "" {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return nil, 0, err
		}
	}
	// Se supone que la base está en el mismo disco, como en una instalación de una sola máquina.
	if err := s.room(max(resp.ContentLength, 0)); err != nil {
		return nil, 0, err
	}
	f, err := os.CreateTemp(s.dir, "osv-*.zip")
	if err != nil {
		return nil, 0, err
	}
	_ = os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(resp.Body, s.max+1))
	if err == nil && n > s.max {
		err = tooBig
	}
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, n, nil
}

// room dice si donde se descarga quedan libres los size bytes de la descarga y, además, minFree.
func (s *Syncer) room(size int64) error {
	dir := s.dir
	if dir == "" {
		dir = os.TempDir()
	}
	free, err := s.free(dir)
	if err != nil {
		return fmt.Errorf("no se pudo mirar cuánto disco queda: %w", err) // idioma: no
	}
	if free < size+minFree {
		return fmt.Errorf("no hay disco para descargar e ingerir: quedan %d MB libres y hacen falta %d MB", free>>20, (size+minFree)>>20) // idioma: no
	}
	return nil
}

func freeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// readEntry deja en buf la entrada descomprimida, con no más de limit+1 bytes diga lo que diga su cabecera.
func readEntry(f *zip.File, buf *bytes.Buffer, limit int64) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	buf.Reset()
	if _, err := buf.ReadFrom(io.LimitReader(rc, limit+1)); err != nil {
		return err
	}
	if int64(buf.Len()) > limit {
		return errors.New("descomprimida pasa el tope por entrada") // idioma: no
	}
	return nil
}

// rowKey identifica una fila (paquete y fallo) en 16 bytes: guardar los textos de todas las de npm eran decenas de MB.
type rowKey [16]byte

func keyOf(name, id string) rowKey {
	sum := sha256.Sum256([]byte(name + "\x00" + id)) // ni el nombre ni el id llevan NUL (clean)
	return rowKey(sum[:16])
}

// contents es lo que se sabe de una descarga tras leerla entera.
type contents struct {
	seen                         map[rowKey]struct{} // todo lo que trae: lo demás se quita
	entries, records, unreadable int
	stored                       int64
}

// read recorre la descarga entrada a entrada y da sus filas a flush por tandas. En memoria quedan un tramo del directorio, una
// entrada, una tanda y las claves.
func (s *Syncer) read(ctx context.Context, ecosystem string, src io.ReaderAt, size, budget int64, flush func([]row) error) (contents, error) {
	got := contents{seen: map[rowKey]struct{}{}}
	var (
		batch             []row
		pending, unzipped int64
		buf               bytes.Buffer
	)
	send := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := flush(batch); err != nil {
			return err
		}
		got.entries += len(batch)
		clear(batch)
		batch, pending = batch[:0], 0
		return nil
	}
	one := func(f *zip.File) error {
		if !strings.HasSuffix(f.Name, ".json") {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		got.records++
		if f.UncompressedSize64 > uint64(s.lim.entryBytes) {
			got.unreadable++
			return nil
		}
		if err := readEntry(f, &buf, s.lim.entryBytes); err != nil {
			return fmt.Errorf("zip: %w", err) // dañado o mentiroso: nada de él es de fiar
		}
		if unzipped += int64(buf.Len()); unzipped > s.lim.unzipped {
			return fmt.Errorf("el zip descomprimido pasa de %d MB", s.lim.unzipped>>20) // idioma: no
		}
		var rec rawRecord
		if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
			got.unreadable++
			return nil
		}
		for _, r := range rowsOf(ecosystem, &rec) {
			key := keyOf(r.Name, r.ID)
			if _, again := got.seen[key]; again { // repetido en la descarga: vale el primero
				continue
			}
			got.seen[key] = struct{}{}
			batch = append(batch, r)
			pending += r.size()
			got.stored += r.size()
		}
		if got.stored > budget {
			return fmt.Errorf("no cabe en el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20) // idioma: no
		}
		if len(got.seen) > s.lim.rows {
			return fmt.Errorf("la descarga trae más de %d filas", s.lim.rows) // idioma: no
		}
		if len(batch) >= s.lim.batchRows || pending >= s.lim.batchBytes {
			return send()
		}
		return nil
	}
	err := s.parts(src, size, func(files []*zip.File) error {
		for _, f := range files {
			if err := one(f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return got, err
	}
	return got, send()
}

func (s *Syncer) ingest(ctx context.Context, ecosystem string, src io.ReaderAt, size, budget int64) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockOSVEcosystem(ctx, ecosystem); err != nil {
		return 0, err
	}
	got, err := s.read(ctx, ecosystem, src, size, budget, func(batch []row) error {
		if err := s.fits(ctx, q); err != nil {
			return err // la transacción se deshace: queda lo anterior
		}
		data, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		return q.UpsertOSVAffected(ctx, store.UpsertOSVAffectedParams{Ecosystem: ecosystem, Entries: data})
	})
	if err != nil {
		return 0, err
	}
	// Vacío o mayormente ilegible es una descarga mala o un formato nuevo: se queda lo anterior.
	if got.entries == 0 || got.unreadable > max(20, got.records/20) {
		return 0, fmt.Errorf("descarga sin usar: %d filas y %d registros ilegibles de %d", got.entries, got.unreadable, got.records) // idioma: no
	}
	if err := s.dropStale(ctx, q, ecosystem, got.seen); err != nil {
		return 0, err
	}
	if err := q.SetOSVSync(ctx, store.SetOSVSyncParams{Ecosystem: ecosystem, Entries: int32(got.entries), Bytes: got.stored}); err != nil {
		return 0, err
	}
	if err := q.DeleteOSVFailure(ctx, ecosystem); err != nil {
		return 0, err
	}
	return got.entries, tx.Commit(ctx)
}

// dropStale quita del ecosistema lo que la descarga ya no trae, mirando lo guardado por páginas.
func (s *Syncer) dropStale(ctx context.Context, q *store.Queries, ecosystem string, seen map[rowKey]struct{}) error {
	page := store.ListOSVKeysParams{Ecosystem: ecosystem, Page: int32(s.lim.stalePage)}
	for {
		rows, err := q.ListOSVKeys(ctx, page)
		if err != nil {
			return err
		}
		var names, ids []string
		for _, r := range rows {
			if _, ok := seen[keyOf(r.Name, r.ID)]; !ok {
				names, ids = append(names, r.Name), append(ids, r.ID)
			}
		}
		if len(names) > 0 {
			if err := q.DeleteOSVKeys(ctx, store.DeleteOSVKeysParams{Ecosystem: ecosystem, Names: names, Ids: ids}); err != nil {
				return err
			}
		}
		if len(rows) < s.lim.stalePage {
			return nil
		}
		last := rows[len(rows)-1]
		page.AfterName, page.AfterID = last.Name, last.ID
	}
}

// fail apunta por qué no se puso al día un ecosistema, para que la administración lo vea. Si jighub se está apagando no es
// un fallo de la descarga.
func (s *Syncer) fail(ctx context.Context, ecosystem string, cause error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // también si lo que falló fue el plazo
	defer cancel()
	if err := store.New(s.pool).SetOSVFailure(ctx, store.SetOSVFailureParams{Ecosystem: ecosystem, Error: failureText(cause)}); err != nil {
		slog.Warn("osv: no se pudo apuntar el fallo", "ecosistema", ecosystem, "error", err)
	}
}

// maxFailure acota lo que se guarda de un error.
const maxFailure = 300 // runas

// failureText es el error como se enseña: sin la dirección pedida, que en un espejo propio puede llevar una clave, y corto.
func failureText(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	text := strings.ToValidUTF8(clean(err.Error()), "")
	if runes := []rune(text); len(runes) > maxFailure {
		text = string(runes[:maxFailure-1]) + "…"
	}
	return text
}
