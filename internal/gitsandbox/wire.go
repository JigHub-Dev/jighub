package gitsandbox

import (
	"encoding/binary"
	"fmt"
	"io"
)

// El protocolo del socket: tramas de un byte de tipo, cuatro de longitud y el contenido. El cliente manda una petición y el
// servicio contesta con trozos de salida y un resultado final. Una conexión, una orden.
const (
	frameRequest = 'r'
	frameStdout  = 'o'
	frameStderr  = 'e'
	frameExit    = 'x'
)

const (
	maxRequest = 128 << 20 // la lista de objetos de un repositorio grande
	maxFrame   = 2 << 20
)

type request struct {
	Probe bool // comprobar el aislamiento en vez de correr git
	Repo  string
	Clone bool
	// Analyze: en vez de git, `jighub git-analizar` sobre Repo, con Args.
	Analyze bool
	Args    []string
	Env     []string
	Stdin   []byte
	SSH     *sshFiles
}

// sshFiles son los archivos que ssh necesita. Las rutas son las de jighub: el servicio las cambia por las suyas en el entorno.
type sshFiles struct {
	KeyPath, PinnedPath, KnownPath string
	Key, Pinned, Known             []byte
}

type result struct {
	Code  int
	Error string
	Known []byte // known_hosts tal como lo dejó ssh
}

func writeFrame(w io.Writer, kind byte, body []byte) error {
	var head [5]byte
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(len(body)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

func readFrame(r io.Reader, limit int) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if uint64(n) > uint64(limit) {
		return 0, nil, fmt.Errorf("trama de %d bytes: pasa el tope", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return head[0], body, nil
}
