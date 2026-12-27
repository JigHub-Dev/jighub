package gitsandbox

// Lo que impide que un repositorio ajeno agote la memoria o saque a jighub de la carpeta del trabajo: opciones de git, topes de lo
// que se guarda de su salida y la revisión de lo que dejó en disco.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// hardArgs va delante de todo git: comprueba los objetos que llegan y acota la memoria con que los trata. Las tres excepciones de
// fsck son defectos corrientes en historias viejas que no hacen daño.
var hardArgs = []string{
	"-c", "transfer.fsckObjects=true",
	"-c", "fetch.fsck.zeroPaddedFilemode=ignore",
	"-c", "fetch.fsck.badTimezone=ignore",
	"-c", "fetch.fsck.missingSpaceBeforeDate=ignore",
	"-c", "core.bigFileThreshold=32m",
	"-c", "core.deltaBaseCacheLimit=64m",
	"-c", "core.packedGitLimit=256m",
	"-c", "core.packedGitWindowSize=32m",
	"-c", "pack.windowMemory=64m",
	"-c", "pack.threads=1",
}

// maxOutput es lo más que Output guarda en memoria. Lo que pueda ser mayor se lee en flujo (StdoutPipe).
const maxOutput = 32 << 20

// ErrTooMuch es lo que devuelve Output cuando git escribe más de lo que jighub admite.
var ErrTooMuch = idioma.NuevoError(textos.EntregaCGitDevolvioDeMas)

// capped guarda hasta max bytes; al pasarlos llama a over una vez y descarta el resto.
type capped struct {
	b    bytes.Buffer
	max  int
	full bool
	over func()
}

func (c *capped) Write(p []byte) (int, error) {
	if !c.full && c.b.Len()+len(p) > c.max {
		c.full = true
		c.over()
	}
	if !c.full {
		c.b.Write(p)
	}
	return len(p), nil
}

// Tail guarda solo el final de lo que se le escribe: un stderr sin fin no llena la memoria.
type Tail struct {
	mu  sync.Mutex
	max int
	b   []byte
}

// NewTail guarda los últimos max bytes.
func NewTail(max int) *Tail { return &Tail{max: max} }

func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if len(p) >= t.max {
		t.b = append(t.b[:0], p[len(p)-t.max:]...)
		return n, nil
	}
	if extra := len(t.b) + len(p) - t.max; extra > 0 {
		t.b = t.b[:copy(t.b, t.b[extra:])]
	}
	t.b = append(t.b, p...)
	return n, nil
}

func (t *Tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// configIncludes y configWorktree: lo que en la configuración de un repositorio haría que git leyera fuera de él.
var (
	configIncludes = regexp.MustCompile(`(?i)\[\s*include`)
	configWorktree = regexp.MustCompile(`(?im)(^|\])\s*worktree\s*(=|$)`)
)

// CheckRepo rechaza un repositorio que pueda llevar a quien lo lea (jighub y jigd, que sí ven otras carpetas) fuera de él:
// enlaces simbólicos, `.git`, `commondir`, `gitdir`, `alternates`, ficheros que no son regulares y configuración que apunte fuera. Se
// mira después de traer algo de fuera y otra vez antes de entregárselo a jigd.
func CheckRepo(repo string) error {
	fi, err := os.Lstat(repo)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return idioma.NuevoError(textos.EntregaCRepoNoEsCarpeta)
	}
	bad := func(rel string) error {
		why := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaCRepoTiene.T(ctx, rel) })
		return textos.EntregaFCon(errors.New(why.ES()), why)
	}
	return filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repo, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel != "." && strings.EqualFold(d.Name(), ".git") { // git lo seguiría como si fuera el repositorio
			return bad(rel)
		}
		if !d.IsDir() && !d.Type().IsRegular() { // enlace, tubería, socket o dispositivo
			return bad(rel)
		}
		switch rel {
		case "commondir", "gitdir", "config.worktree", "objects/info/alternates", "objects/info/http-alternates":
			return bad(rel)
		case "config":
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			b, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
			if err != nil {
				return err
			}
			if len(b) > 64<<10 || configIncludes.Match(b) || configWorktree.Match(b) {
				return bad(rel)
			}
		}
		return nil
	})
}

// knownFor deja de un known_hosts solo las líneas de la máquina a la que se va a conectar: el trabajo no tiene por qué saber con
// quién hablan los demás.
func knownFor(alias string, known []byte) []byte {
	var out strings.Builder
	for _, line := range strings.Split(string(known), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == alias {
			out.WriteString(line + "\n")
		}
	}
	return []byte(out.String())
}
