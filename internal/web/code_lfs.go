package web

import (
	"bytes"
	"strconv"
)

// lfsSize lee un puntero de Git LFS: da el tamaño que declara el archivo que falta. Importar trae el puntero, no el contenido,
// y sin decirlo el archivo parece roto.
func lfsSize(data []byte) (int64, bool) {
	rest, ok := bytes.CutPrefix(data, []byte("version https://git-lfs.github.com/spec/"))
	if !ok || len(data) > 1024 { // la especificación no deja que un puntero pase de ahí
		return 0, false
	}
	for _, line := range bytes.Split(rest, []byte("\n")) {
		if n, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("size ")); ok {
			size, err := strconv.ParseInt(string(n), 10, 64)
			return size, err == nil && size >= 0
		}
	}
	return 0, false
}
