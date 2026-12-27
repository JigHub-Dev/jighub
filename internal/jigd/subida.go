package jigd

// Cómo viaja el contenido de un `land`. Es la única pieza que lo decide: el editor, las propuestas y la subida desde el navegador
// entran por `Land` con `LandFile`. Lo que cabe va dentro de la petición (texto o base64) y lo demás sube antes por `blob_put` y se
// nombra por su hash. Todo sigue siendo un solo `land`: nunca se parte un cambio en varios.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"unicode/utf8"

	"lukechampine.com/blake3"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// CapBlobPut es la capacidad de `ping` que dice que existen `blob_missing`, `blob_put` y `files[].blob`.
const CapBlobPut = "blob_put"

const (
	inlineBytes = 3 << 20 // contenido decodificado que jig admite dentro de una petición
	// inlineRequest es lo que pueden ocupar `files` en la petición de 4 MiB: queda sitio para el motivo, las notas y el sobre.
	inlineRequest = 4<<20 - 256<<10
	entryOverhead = 110     // lo que ocupa una entrada de `files` además de su ruta y su contenido
	blobPart      = 2 << 20 // bytes decodificados de cada parte de `blob_put`

	plainFiles = 1000   // archivos por `land` en un jig sin `blob_put`
	blobFiles  = 20_000 // y en uno que lo tiene
)

// Topes de jighub para una subida cuando jig recibe contenido grande. UploadBytes cabe, con las cabeceras del formulario, bajo los
// 100 MB por petición de Cloudflare.
const (
	uploadBytes     = 90 << 20
	UploadFiles     = 5000     // el tope de archivos de una subida desde la web
	UploadFileBytes = 10 << 20 // `[land] max_file_bytes` de jig por defecto
	UploadCommits   = 10_000   // `[intake] push_commits` de jig por defecto
)

// UploadLimits son los topes de «jig git upload» que jigd anuncia en `ping` (`limits`, jig @354). FilesPerProject 0: sin tope.
type UploadLimits struct {
	LandMaxBytes    int64 `json:"land_max_bytes"`
	MaxFileBytes    int64 `json:"max_file_bytes"`
	PushCommits     int64 `json:"push_commits"`
	FilesPerProject int64 `json:"files_per_project"`
}

// UploadLimits pregunta a jigd los topes de «jig git upload». nil sin error: este jigd no los anuncia.
func (c *Client) UploadLimits(ctx context.Context) (*UploadLimits, error) {
	var ping struct {
		Limits *UploadLimits `json:"limits"`
	}
	err := c.Call(WithTrunk(ctx, ""), "ping", nil, &ping)
	return ping.Limits, err
}

// LandLimits dice cuánto admite un cambio con archivos según lo que anuncia jigd.
type LandLimits struct {
	Blobs        bool  // jigd recibe contenido por partes
	MaxFiles     int   // archivos en un solo cambio
	MaxBytes     int64 // suma del contenido
	MaxFileBytes int64 // cada archivo
}

func landLimits(capabilities []string) LandLimits {
	if slices.Contains(capabilities, CapBlobPut) {
		return LandLimits{Blobs: true, MaxFiles: UploadFiles, MaxBytes: uploadBytes, MaxFileBytes: UploadFileBytes}
	}
	return LandLimits{MaxFiles: plainFiles, MaxBytes: inlineBytes, MaxFileBytes: inlineBytes}
}

func (c *Client) capabilities(ctx context.Context) ([]string, error) {
	var ping struct {
		Capabilities []string `json:"capabilities"`
	}
	err := c.Call(WithTrunk(ctx, ""), "ping", nil, &ping)
	return ping.Capabilities, err
}

// LandLimits pregunta a jigd los topes de una subida, para decirlos antes de subir.
func (c *Client) LandLimits(ctx context.Context) (LandLimits, error) {
	caps, err := c.capabilities(ctx)
	if err != nil {
		return LandLimits{}, err
	}
	if !slices.Contains(caps, CapLandFilesBase) {
		return LandLimits{}, outdatedErr("land", "su «land» no une contra la base de la edición") // idioma: no (error del protocolo con jigd)
	}
	return landLimits(caps), nil
}

// ---------- contenido en disco ----------

// Spooled es un contenido guardado en un archivo local mientras dura una petición: se lee por partes, nunca entero en memoria.
type Spooled struct {
	File string
	Size int64
	Hash string // BLAKE3 del contenido entero, en hex: el mismo hash que usa jig
}

// ErrSpoolTooLarge dice que el contenido pasa del máximo que se pidió a Spool.
var ErrSpoolTooLarge = idioma.NuevoError(textos.EntregaFContenidoTope)

// Spool copia r a un archivo nuevo de dir, con su tamaño y su hash. Con más de max bytes devuelve ErrSpoolTooLarge y no deja nada.
// Quien llama borra dir al terminar.
func Spool(dir string, r io.Reader, max int64) (*Spooled, error) {
	f, err := os.CreateTemp(dir, "c-*")
	if err != nil {
		return nil, err
	}
	h := blake3.New(32, nil)
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = ErrSpoolTooLarge
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return nil, err
	}
	return &Spooled{File: f.Name(), Size: n, Hash: hex.EncodeToString(h.Sum(nil))}, nil
}

// Bytes lee el contenido entero: solo para lo que ya se sabe pequeño (una propuesta, que guarda el contenido en la base).
func (s *Spooled) Bytes() ([]byte, error) { return os.ReadFile(s.File) }

// ---------- la petición ----------

func (f LandFile) size() int64 {
	if f.Source != nil {
		return f.Source.Size
	}
	return int64(len(f.Content))
}

func (f LandFile) hash() string {
	if f.Source != nil {
		return f.Source.Hash
	}
	sum := blake3.Sum256(f.Content)
	return hex.EncodeToString(sum[:])
}

func (f LandFile) content() ([]byte, error) {
	if f.Source != nil {
		return f.Source.Bytes()
	}
	if f.Content == nil {
		return []byte{}, nil
	}
	return f.Content, nil
}

// encodeInline elige cómo va un contenido dentro de la petición: texto o base64, lo que ocupe menos.
func encodeInline(content []byte) (key string, val any, n int, err error) {
	key, val, n = "content_base64", content, (len(content)+2)/3*4+2
	if utf8.Valid(content) {
		text, err := json.Marshal(string(content))
		if err != nil {
			return "", nil, 0, err
		}
		if len(text) <= n {
			key, val, n = "content", json.RawMessage(text), len(text)
		}
	}
	return key, val, n, nil
}

// wireFiles arma `files`. Los contenidos entran en la petición del menor al mayor mientras quepan; devuelve aparte los que no, que
// van nombrados por su hash y hay que subir antes. Sin blobs, lo que no quepa es un `too_large` y no se manda nada.
func wireFiles(files []LandFile, blobs bool) (out []map[string]any, big []LandFile, err error) {
	maxFiles := plainFiles
	if blobs {
		maxFiles = blobFiles
	}
	if len(files) > maxFiles {
		return nil, nil, tooLargeErr(blobs)
	}
	out = make([]map[string]any, len(files))
	line := 0
	var order []int
	for i, f := range files {
		path, err := json.Marshal(f.Path)
		if err != nil {
			return nil, nil, err
		}
		line += len(path) + entryOverhead
		out[i] = map[string]any{"path": f.Path}
		if f.Delete {
			out[i]["delete"] = true
			continue
		}
		if !f.KeepMode {
			out[i]["executable"] = f.Exec
		}
		order = append(order, i)
	}
	if line > inlineRequest {
		return nil, nil, tooLargeErr(blobs)
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(files[a].size(), files[b].size()) })
	var raw int64
	for _, i := range order {
		f := files[i]
		if raw+f.size() <= inlineBytes {
			content, err := f.content()
			if err != nil {
				return nil, nil, err
			}
			key, val, n, err := encodeInline(content)
			if err != nil {
				return nil, nil, err
			}
			if line+n <= inlineRequest {
				out[i][key] = val
				raw, line = raw+f.size(), line+n
				continue
			}
		}
		if !blobs {
			return nil, nil, tooLargeErr(blobs)
		}
		out[i]["blob"] = f.hash()
		big = append(big, f)
	}
	return out, big, nil
}

func tooLargeErr(blobs bool) error {
	msg := "no se puede guardar de una vez más de 3 MiB o más de 1000 archivos: este jig todavía no recibe contenido grande. No se guardó nada; divide el cambio o súbelo con la CLI de jig." // idioma: no, API y MCP; la web lo dice a su manera
	if blobs {
		msg = "el cambio tiene demasiados archivos o rutas demasiado largas para un solo `land`. No se guardó nada; divídelo." // idioma: no, API y MCP
	}
	return &Error{Op: "land", Code: "InvalidArgument", Details: json.RawMessage(`{"reason":"too_large"}`), Message: msg}
}

// ---------- blob_put ----------

// uploadBlobs sube por partes los contenidos que jig todavía no puede nombrar.
func (c *Client) uploadBlobs(ctx context.Context, project string, big []LandFile, gate func() error) error {
	if len(big) == 0 {
		return nil
	}
	byHash := map[string]LandFile{}
	for _, f := range big {
		byHash[f.hash()] = f
	}
	wanted := make([]string, 0, len(byHash))
	for h := range byHash {
		wanted = append(wanted, h)
	}
	slices.Sort(wanted)
	var missing struct {
		Missing []string `json:"missing"`
	}
	if err := c.Call(ctx, "blob_missing", map[string]any{"project": project, "hashes": wanted}, &missing); err != nil {
		return err
	}
	for _, h := range missing.Missing {
		f, ok := byHash[h]
		if !ok {
			return errors.New("jigd pidió un contenido que jighub no le anunció") // idioma: no (error del protocolo con jigd)
		}
		if err := c.putBlob(ctx, project, h, f, gate); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) putBlob(ctx context.Context, project, hash string, f LandFile, gate func() error) error {
	size := f.size()
	var src io.ReaderAt = bytes.NewReader(f.Content)
	if f.Source != nil {
		file, err := os.Open(f.Source.File)
		if err != nil {
			return err
		}
		defer file.Close()
		src = file
	}
	buf := make([]byte, min(int64(blobPart), size))
	var off int64
	resumed := 0
	for {
		if gate != nil {
			if err := gate(); err != nil {
				return err
			}
		}
		part := buf[:min(int64(len(buf)), size-off)]
		if len(part) > 0 {
			if n, err := src.ReadAt(part, off); n != len(part) {
				return fmt.Errorf("no se pudo leer el contenido que se iba a subir: %w", err) // idioma: no, registro
			}
		}
		last := off+int64(len(part)) == size
		var res struct {
			Stored bool  `json:"stored"`
			Next   int64 `json:"next"`
		}
		err := c.Call(ctx, "blob_put", map[string]any{"project": project, "hash": hash, "offset": off, "data": part, "last": last}, &res)
		if next, ok := resumeFrom(err); ok && next >= 0 && next <= size && resumed < 3 {
			off, resumed = next, resumed+1 // jig tiene menos (o más) de lo que creíamos: se sigue desde donde dice
			continue
		}
		switch {
		case err != nil:
			return err
		case res.Stored:
			return nil
		case last || res.Next <= off || res.Next > size:
			return fmt.Errorf("jigd blob_put: la subida no avanza (parte en %d de %d, siguiente %d)", off, size, res.Next) // idioma: no (error del protocolo con jigd)
		}
		off = res.Next
	}
}

// resumeFrom lee el `next` de un `blob_put` que dejaba un hueco.
func resumeFrom(err error) (int64, bool) {
	var e *Error
	var d struct {
		Reason string `json:"reason"`
		Next   *int64 `json:"next"`
	}
	if !errors.As(err, &e) || e.Code != "InvalidArgument" || json.Unmarshal(e.Details, &d) != nil || d.Reason != "offset" || d.Next == nil {
		return 0, false
	}
	return *d.Next, true
}

// unknownBlob dice si el `land` rechazó un contenido que ya no está en la espera (caduca a la hora).
func unknownBlob(err error) bool {
	var e *Error
	var d struct {
		Reason string `json:"reason"`
	}
	return errors.As(err, &e) && e.Code == "InvalidArgument" && json.Unmarshal(e.Details, &d) == nil && d.Reason == "unknown_blob"
}
