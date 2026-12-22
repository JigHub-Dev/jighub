package onboarding

// Cuánto va a guardar jig al importar un clon, antes de pedírselo: el contenido (sin comprimir) de cada archivo distinto que haya
// pasado por la historia de primer padre de la rama, incluido lo que luego no versiona (node_modules/ y compañía, que jig
// guarda y suelta en su limpieza), y un manifiesto (la lista entera del árbol) por cada confirmación que lo cambia. Es lo que
// ocupa nada más entrar; la limpieza de jig lo comprime después, a menudo mucho.

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/gitsandbox"
)

// entryBytes es lo que ocupa en el manifiesto de jig una entrada, además de su ruta:
// `"…":{"kind":{"type":"file","executable":false},"hash":"<64>","size":<n>},`.
const entryBytes = 135

// manifestBytes es el manifiesto vacío: `{"entries":{}}`.
const manifestBytes = 14

// Lo más que se admite de un repositorio ajeno: rutas y contenidos distintos, lo que suman las rutas y un solo archivo.
const (
	maxEntries   = 1 << 20
	maxPathBytes = 64 << 20
	maxFileBytes = 1 << 30
)

// seen lleva la cuenta de lo distinto visto en un repositorio; over dice que pasa de lo que se admite.
type seen struct {
	blobs     map[string]bool
	paths     int
	pathBytes int
}

func (v *seen) path(p string) { v.paths++; v.pathBytes += len(p) }

func (v *seen) over() bool {
	return len(v.blobs) > maxEntries || v.paths > maxEntries || v.pathBytes > maxPathBytes
}

// EstimateStored son los bytes que jig guardará al importar la rama `branch` del clon (history false: solo la punta).
func EstimateStored(ctx context.Context, repo, branch string, history bool) (int64, error) {
	v := &seen{blobs: map[string]bool{}}
	var manifests int64
	if history {
		var err error
		if manifests, err = walkHistory(ctx, repo, branch, v); err != nil {
			return 0, err
		}
	} else {
		manifests = manifestBytes
		err := gitStream(ctx, repo, 0, func(line string) error {
			meta, path, ok := strings.Cut(line, "\t")
			if f := strings.Fields(meta); ok && len(f) == 3 && f[1] == "blob" {
				v.blobs[f[2]] = true
				v.path(path)
				if v.over() {
					return tooComplex()
				}
				if versioned(path) {
					manifests += int64(len(path)) + entryBytes
				}
			}
			return nil
		}, "ls-tree", "-r", "-z", "--full-tree", branch)
		if err != nil {
			return 0, err
		}
	}
	size, err := blobBytes(ctx, repo, v.blobs)
	return size + manifests, err
}

// versioned dice si jig deja la ruta en el árbol (lo que está en una carpeta que se regenera no entra al manifiesto).
func versioned(path string) bool {
	parts := strings.Split(path, "/")
	return !slices.ContainsFunc(parts[:len(parts)-1], func(p string) bool { return p == "node_modules" || p == "target" || p == ".venv" })
}

// walkHistory recorre los cambios de primer padre, de la raíz a la punta: apunta en v cada contenido y devuelve lo que
// suman los manifiestos.
func walkHistory(ctx context.Context, repo, branch string, v *seen) (int64, error) {
	var total, tree int64 = 0, manifestBytes
	present := map[string]bool{}
	changed := false
	commit := func() {
		if changed {
			total, changed = total+tree, false
		}
	}
	meta := ""
	err := gitStream(ctx, repo, 0, func(token string) error {
		if meta != "" { // la ruta del cambio anterior
			f := strings.Fields(meta)
			meta = ""
			if len(f) < 5 {
				return nil
			}
			mode, sha, status := f[1], f[3], f[4]
			if status != "D" && mode != "160000" {
				v.blobs[sha] = true
			}
			if !versioned(token) {
				// No entra al manifiesto, pero jig la recorre igual: cuenta como ruta.
				if _, known := present[token]; !known {
					present[token] = false
					v.path(token)
				}
				if v.over() {
					return tooComplex()
				}
				return nil
			}
			here := status != "D" && mode != "160000"
			if here != present[token] {
				n := int64(len(token)) + entryBytes
				if !here {
					n = -n
				}
				tree += n
				if _, known := present[token]; !known {
					v.path(token)
				}
				present[token] = here
			}
			changed = true
			if v.over() {
				return tooComplex()
			}
			return nil
		}
		t := strings.TrimLeft(token, "\n")
		if strings.HasPrefix(t, "\x01") {
			commit()
			t = strings.TrimLeft(t[1:], "\n")
		}
		if strings.HasPrefix(t, ":") {
			meta = t
		}
		return nil
	}, "log", "--first-parent", "--reverse", "--diff-merges=first-parent", "--root",
		"--raw", "--no-renames", "--no-abbrev", "--no-textconv", "-z", "--format=tformat:%x01", branch, "--")
	if err != nil {
		return 0, err
	}
	commit()
	return total, nil
}

// blobBytes suma el tamaño sin comprimir de esos objetos.
func blobBytes(ctx context.Context, repo string, blobs map[string]bool) (int64, error) {
	var in strings.Builder
	for sha := range blobs {
		in.WriteString(sha)
		in.WriteByte('\n')
	}
	cmd := gitsandbox.Command(ctx, repo, "cat-file", "--batch-check=%(objectsize)")
	cmd.Env = readEnv()
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, line := range strings.Fields(string(out)) {
		if n, err := strconv.ParseInt(line, 10, 64); err == nil {
			if n > maxFileBytes {
				return 0, &Failure{Code: CodeTooBig, Permanent: true, Msg: "El repositorio tiene un archivo de más de 1 GB, que este servidor no admite."}
			}
			total += n
		}
	}
	return total, nil
}
