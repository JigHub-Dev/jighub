package terminal

// `actualizar` y el aviso de versión nueva. La instalación dice su versión en GET /jh/version.json ({"version":"…"}) y
// sirve el paquete en /descargas/jh/<versión>/jh-<sistema>-<máquina>.tar.gz, con su suma en el mismo nombre + .sha256.
// 404 es publicación apagada. Todo sale del servidor de la sesión y sin token; no se degrada ni se piden permisos.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

// Version es la de este jh; se fija al compilar con -ldflags "-X jighub/internal/terminal.Version=…".
var Version = "dev"

// agenteHTTP es el User-Agent de jh: la instalación apunta con qué versión entra cada cuenta.
func agenteHTTP() string { return terminalid.ClientID + "/" + Version }

const (
	rutaVersion = "/jh/version.json"

	archivoAviso = "aviso-version.json"
	plazoAviso   = time.Second
	cacheAviso   = 6 * time.Hour

	maxPaquete   = 100 << 20
	maxPrograma  = 200 << 20
	ejecutableJh = "jh"
)

var (
	reVersionPublicada = regexp.MustCompile(`^[0-9A-Za-z@][0-9A-Za-z._-]{0,63}$`)
	reVersionOrdenable = regexp.MustCompile(`^[v@]?[0-9]+([.-]r?[0-9]+)*$`)
	reCifras           = regexp.MustCompile(`[0-9]+`)
)

// cifras son los números de una versión («2300-r2», «v1.4»); falso si no se puede ordenar («dev»).
func cifras(v string) ([]uint64, bool) {
	if !reVersionOrdenable.MatchString(v) {
		return nil, false
	}
	var n []uint64
	for _, x := range reCifras.FindAllString(v, -1) {
		u, err := strconv.ParseUint(x, 10, 64)
		if err != nil {
			return nil, false
		}
		n = append(n, u)
	}
	return n, true
}

// masNueva dice si a es posterior a b; falso también si alguna no se puede ordenar.
func masNueva(a, b string) bool {
	x, okx := cifras(a)
	y, oky := cifras(b)
	return okx && oky && slices.Compare(x, y) > 0
}

// publicada pregunta qué versión de jh sirve la instalación. «» sin error: la publicación está apagada.
func (p *peticion) publicada(ctx context.Context, base string) (string, error) {
	r, err := pedir(ctx, p.e.Transporte, base, http.MethodGet, rutaVersion, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if r.estado == http.StatusNotFound {
		return "", nil
	}
	if r.estado != http.StatusOK {
		return "", errorAPI(r)
	}
	var x struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(r.datos, &x) != nil || !reVersionPublicada.MatchString(x.Version) {
		return "", fallo(salidaServidor, "El servidor contestó algo que no se entiende al preguntar la versión de jh.")
	}
	return x.Version, nil
}

type avisoGuardado struct {
	Servidor string    `json:"servidor"`
	Version  string    `json:"version"`
	Visto    time.Time `json:"visto"`
}

// avisarVersion escribe una línea en los errores si la instalación publica un jh posterior a este. Pregunta como mucho una
// vez cada seis horas, con un segundo de plazo, y ningún fallo suyo se ve.
func (p *peticion) avisarVersion() {
	if _, ok := cifras(Version); !ok || p.ctx.Err() != nil || p.fija != nil { // con el token del entorno nada va a disco
		return
	}
	alm, err := p.ranura()
	if err != nil {
		return
	}
	// Solo hace falta el servidor: el que la orden ya leyó vale aunque haya pasado su plazo.
	var s sesion
	if c := p.leida; c != nil && c.dir == alm.dir {
		s = c.s
	} else if s, err = alm.leerPropia(); err != nil {
		return
	}
	ruta := filepath.Join(alm.dir, archivoAviso)
	var c avisoGuardado
	if raw, err := os.ReadFile(ruta); err == nil {
		_ = json.Unmarshal(raw, &c)
	}
	ahora := p.e.Ahora()
	if edad := ahora.Sub(c.Visto); c.Servidor != s.Servidor || edad < 0 || edad >= cacheAviso {
		ctx, cancel := context.WithTimeout(sinReintentos(p.ctx), plazoAviso)
		defer cancel()
		v, _ := p.publicada(ctx, s.Servidor) // un fallo también se apunta: no se repite en cada orden
		c = avisoGuardado{Servidor: s.Servidor, Version: v, Visto: ahora}
		if raw, err := json.Marshal(c); err == nil {
			_ = reemplazar(ruta, bytes.NewReader(raw), 0o600)
		}
	}
	if masNueva(c.Version, Version) {
		p.avisa(terminalid.Nombre + p.tr(": hay una versión nueva (") + linea(c.Version) + "; tienes " + linea(Version) + p.tr("). Ponla con: ") + terminalid.Nombre + " actualizar")
	}
}

func (p *peticion) avisa(s string) { _, _ = io.WriteString(p.err, s+"\n") }

// reemplazar escribe junto a destino y renombra: destino nunca queda a medias.
func reemplazar(destino string, r io.Reader, modo os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(destino), ".jh-nuevo-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }() // sin efecto si ya se renombró
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	if err := f.Chmod(modo); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), destino)
}

// paqueteDe es el nombre del paquete para un sistema de Go; falso si no se publica para él.
func paqueteDe(sistema, maquina string) (string, bool) {
	s := map[string]string{"linux": "linux", "darwin": "macos"}[sistema]
	m := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[maquina]
	return "jh-" + s + "-" + m + ".tar.gz", s != "" && m != ""
}

// sacarPrograma devuelve la entrada «jh» del paquete. Ninguna otra se lee y ninguna ruta del tar se usa para escribir.
func sacarPrograma(paquete []byte) ([]byte, error) {
	malo := fallo(salidaServidor, "El paquete no trae un ejecutable jh que se pueda usar: no se cambió nada.")
	gz, err := gzip.NewReader(bytes.NewReader(paquete))
	if err != nil {
		return nil, malo
	}
	t := tar.NewReader(gz)
	for {
		h, err := t.Next()
		if err != nil {
			return nil, malo
		}
		if h.Typeflag != tar.TypeReg || strings.TrimPrefix(h.Name, "./") != ejecutableJh {
			continue
		}
		datos, err := io.ReadAll(io.LimitReader(t, maxPrograma+1))
		if err != nil || len(datos) == 0 || len(datos) > maxPrograma {
			return nil, malo
		}
		return datos, nil
	}
}

func (p *peticion) bajarPaquete(base, ruta string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ruta, nil)
	if err != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != base {
		return nil, fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.Header.Set("User-Agent", agenteHTTP())
	cliente := clienteHTTP(base, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto
	r, err := mandar(ctx, cliente, claseLectura, req, p.tr("No se pudo bajar la versión nueva."))
	if err != nil {
		return nil, err
	}
	res := r.abierta
	defer res.Body.Close()
	if res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusServiceUnavailable {
		return nil, errorAPI(r)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fallo(salidaDe(res.StatusCode), "El servidor no entregó la versión nueva.")
	}
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxPaquete+1))
	if err != nil || len(datos) > maxPaquete {
		return nil, fallo(salidaServidor, "La descarga se cortó o pasa de 100 MiB.")
	}
	return datos, nil
}

func (p *peticion) programa() (string, error) {
	ruta := p.e.Programa
	if ruta == "" {
		var err error
		if ruta, err = os.Executable(); err != nil {
			return "", err
		}
	}
	return filepath.EvalSymlinks(ruta) // se cambia el archivo, no el enlace que lleve a él
}

func (p *peticion) actualizar() error {
	s, err := p.sesionGuardadaODelEntorno()
	if err != nil {
		return err
	}
	nueva, err := p.publicada(p.ctx, s.Servidor)
	if err != nil {
		return err
	}
	if nueva == "" {
		return fallo(salidaNoExiste, s.Servidor+" no publica jh (actualizaciones apagadas): pide el programa a quien lleva la instalación.")
	}
	actual, ordenable := cifras(Version)
	otra, comparable := cifras(nueva)
	switch {
	case nueva == Version || ordenable && comparable && slices.Equal(actual, otra):
		p.di("Ya tienes la versión %s.", linea(Version))
		return nil
	case ordenable && !comparable:
		return fallo(salidaRechazo, "No se sabe si "+linea(nueva)+" es posterior a "+linea(Version)+": no se cambia nada.")
	case ordenable && slices.Compare(otra, actual) < 0:
		p.di("Tienes la versión %s y %s publica la %s, que es anterior: no se cambia nada.", linea(Version), s.Servidor, linea(nueva))
		return nil
	}
	paquete, ok := paqueteDe(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return fallo(salidaNoExiste, "No se publica jh para este sistema.")
	}
	destino, err := p.programa()
	if err != nil {
		return fallo(salidaOtro, "No se sabe dónde está este jh: no se cambió nada.")
	}
	ruta := "/descargas/jh/" + nueva + "/" + paquete
	r, err := pedir(p.ctx, p.e.Transporte, s.Servidor, http.MethodGet, ruta+".sha256", nil, nil, nil)
	if err != nil {
		return err
	}
	if r.estado != http.StatusOK {
		return errorAPI(r)
	}
	campos := strings.Fields(string(r.datos))
	if len(campos) == 0 || len(campos[0]) != 2*sha256.Size {
		return fallo(salidaServidor, "El servidor no dio la suma SHA-256 del paquete: no se cambió nada.")
	}
	datos, err := p.bajarPaquete(s.Servidor, ruta)
	if err != nil {
		return err
	}
	if h := sha256.Sum256(datos); !strings.EqualFold(hex.EncodeToString(h[:]), campos[0]) {
		return fallo(salidaServidor, "El paquete no coincide con su SHA-256: no se cambió nada.")
	}
	programa, err := sacarPrograma(datos)
	if err != nil {
		return err
	}
	modo := os.FileMode(0o755)
	if st, err := os.Stat(destino); err == nil {
		modo = st.Mode().Perm() | 0o100
	}
	if err := reemplazar(destino, bytes.NewReader(programa), modo); errors.Is(err, os.ErrPermission) {
		return fallo(salidaOtro, "No se puede escribir en "+filepath.Dir(destino)+". "+terminalid.Nombre+" no pide permisos de administrador: instálalo en una carpeta tuya.")
	} else if err != nil {
		return fallo(salidaOtro, "No se pudo cambiar "+destino+": sigue el de antes.")
	}
	p.di("%s actualizado de %s a %s (%s).", terminalid.Nombre, linea(Version), linea(nueva), linea(destino))
	return nil
}
