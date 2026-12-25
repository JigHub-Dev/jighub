package osv

// Descarga e ingestión. Lo único que sale de la instalación es la petición de <url>/<ecosistema>/all.zip.
//
// El zip es entrada ajena: tiene topes de bytes descargados, de entradas, de directorio, por entrada y descomprimidos; va a un
// archivo temporal ya borrado (solo queda el descriptor), se lee entrada a entrada y nunca se extrae ninguna ruta suya.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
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
	// syncMemory es lo que se aparta en tope.Heavy mientras se ingiere: el directorio del zip de npm (cientos de miles de
	// entradas), una entrada grande, una tanda de filas y las claves (nombre e id) de todo lo que trae.
	syncMemory      = 160 << 20
	downloadTimeout = 15 * time.Minute
	// minFree es lo que tiene que quedar libre, además de la descarga, para escribirla: la ingesta hace crecer la base y su
	// registro de escritura (medido: hasta 1,3 GB con la base completa) y, sin sitio para él, PostgreSQL se cae entero.
	minFree = 2 << 30
)

type limits struct {
	entries    int   // entradas del zip
	dirBytes   int64 // lo que se lee para abrirlo: acota la memoria del directorio
	entryBytes int64 // una entrada descomprimida
	unzipped   int64 // todas descomprimidas
	batchRows  int
	batchBytes int64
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
		batchRows: 2000, batchBytes: 4 << 20}
	// Una dirección puesta por quien administra puede ser un espejo de la red interna; la de fábrica, no. En los dos casos una
	// redirección a otra máquina o de https a http no se sigue (netguard).
	s.client = netguard.NewClient(netguard.Options{AllowPrivate: s.url != DefaultURL, Timeout: downloadTimeout, MaxRedirects: 3})
	return s
}

// SyncStale pone al día los ecosistemas cuya última descarga buena tiene más de maxAge. El que falla no frena a los demás y
// conserva lo que tenía.
func (s *Syncer) SyncStale(ctx context.Context, maxAge time.Duration) error {
	done, err := New(store.New(s.pool)).Synced(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, eco := range Ecosystems() {
		if at, ok := done[eco]; ok && time.Since(at) < maxAge {
			continue
		}
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if err := s.Sync(ctx, eco); err != nil {
			slog.Warn("osv: no se pudo poner al día; queda lo anterior", "ecosistema", eco, "error", err)
			errs = append(errs, fmt.Errorf("%s: %w", eco, err))
		}
	}
	return errors.Join(errs...)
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
		return 0, fmt.Errorf("lo guardado ya llena el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20)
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
		return fmt.Errorf("las tablas de OSV ocupan %d MB y el tope es %d MB (JIGHUB_OSV_DB_MAX_MB; VACUUM FULL osv_affected recupera lo que quede sin usar)",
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
		return nil, 0, fmt.Errorf("la descarga contestó %d", resp.StatusCode)
	}
	tooBig := fmt.Errorf("la descarga pasa el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20)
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
		return fmt.Errorf("no se pudo mirar cuánto disco queda: %w", err)
	}
	if free < size+minFree {
		return fmt.Errorf("no hay disco para descargar e ingerir: quedan %d MB libres y hacen falta %d MB", free>>20, (size+minFree)>>20)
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

var errDirectory = errors.New("el directorio del zip es demasiado grande")

// budgetReader corta lo que se lee mientras se abre el zip; después (open) deja pasar.
type budgetReader struct {
	r    io.ReaderAt
	left int64
	open bool
}

func (b *budgetReader) ReadAt(p []byte, off int64) (int, error) {
	if !b.open {
		if int64(len(p)) > b.left {
			return 0, errDirectory
		}
		b.left -= int64(len(p))
	}
	return b.r.ReadAt(p, off)
}

// countEntries cuenta las firmas del directorio central leyendo en flujo, hasta pasar de most: lo que el final del zip diga
// que trae puede ser mentira, y zip.NewReader guarda en memoria todas las que encuentre.
func countEntries(r io.ReaderAt, size int64, most int) (int, error) {
	signature := []byte("PK\x01\x02")
	src := io.NewSectionReader(r, 0, size)
	buf := make([]byte, 64<<10)
	n, carry := 0, 0
	for {
		m, err := src.Read(buf[carry:])
		data := buf[:carry+m]
		n += bytes.Count(data, signature)
		if n > most || err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		carry = min(len(data), len(signature)-1)
		copy(buf, data[len(data)-carry:])
	}
}

func (s *Syncer) openZip(src io.ReaderAt, size int64) (*zip.Reader, error) {
	n, err := countEntries(src, size, s.lim.entries)
	if err != nil {
		return nil, err
	}
	if n > s.lim.entries {
		return nil, fmt.Errorf("el zip trae más de %d entradas", s.lim.entries)
	}
	guard := &budgetReader{r: src, left: s.lim.dirBytes}
	zr, err := zip.NewReader(guard, size)
	// ErrInsecurePath da igual: ningún nombre del zip se usa como ruta.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("zip: %w", err)
	}
	guard.open = true
	return zr, nil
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
		return errors.New("descomprimida pasa el tope por entrada")
	}
	return nil
}

func (s *Syncer) ingest(ctx context.Context, ecosystem string, src io.ReaderAt, size, budget int64) (int, error) {
	zr, err := s.openZip(src, size)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockOSVEcosystem(ctx, ecosystem); err != nil {
		return 0, err
	}
	var (
		batch                        []row
		pending, stored, unzipped    int64
		entries, records, unreadable int
		buf                          bytes.Buffer
		names, ids                   []string // todo lo que trae la descarga: lo demás se quita
	)
	seen := map[[2]string]bool{}
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := s.fits(ctx, q); err != nil {
			return err // la transacción se deshace: queda lo anterior
		}
		data, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		entries += len(batch)
		batch, pending = batch[:0], 0
		return q.UpsertOSVAffected(ctx, store.UpsertOSVAffectedParams{Ecosystem: ecosystem, Entries: data})
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".json") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		records++
		if f.UncompressedSize64 > uint64(s.lim.entryBytes) {
			unreadable++
			continue
		}
		if err := readEntry(f, &buf, s.lim.entryBytes); err != nil {
			return 0, fmt.Errorf("zip: %w", err) // dañado o mentiroso: nada de él es de fiar
		}
		if unzipped += int64(buf.Len()); unzipped > s.lim.unzipped {
			return 0, fmt.Errorf("el zip descomprimido pasa de %d MB", s.lim.unzipped>>20)
		}
		var rec rawRecord
		if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
			unreadable++
			continue
		}
		for _, r := range rowsOf(ecosystem, &rec) {
			key := [2]string{r.Name, r.ID}
			if seen[key] { // repetido en la descarga: vale el primero
				continue
			}
			seen[key] = true
			names, ids = append(names, r.Name), append(ids, r.ID)
			batch = append(batch, r)
			pending += r.size()
			stored += r.size()
		}
		if stored > budget {
			return 0, fmt.Errorf("no cabe en el tope de %d MB (JIGHUB_OSV_MAX_MB)", s.max>>20)
		}
		if len(batch) >= s.lim.batchRows || pending >= s.lim.batchBytes {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := flush(); err != nil {
		return 0, err
	}
	// Vacío o mayormente ilegible es una descarga mala o un formato nuevo: se queda lo anterior.
	if entries == 0 || unreadable > max(20, records/20) {
		return 0, fmt.Errorf("descarga sin usar: %d filas y %d registros ilegibles de %d", entries, unreadable, records)
	}
	if err := q.DeleteOSVStale(ctx, store.DeleteOSVStaleParams{Ecosystem: ecosystem, Names: names, Ids: ids}); err != nil {
		return 0, err
	}
	if err := q.SetOSVSync(ctx, store.SetOSVSyncParams{Ecosystem: ecosystem, Entries: int32(entries), Bytes: stored}); err != nil {
		return 0, err
	}
	return entries, tx.Commit(ctx)
}
