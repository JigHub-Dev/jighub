package terminal

// Proponer lo que hay en una carpeta de jig: con revisión exigida `jig land` no entra, y el cambio va por propuesta. jig dice
// qué archivos cambió la carpeta y sobre qué @N; el contenido se lee del disco y va entero, sin fabricar un parche.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"jighub/internal/terminalid"
)

// maxCarpeta es lo que pueden pesar en total los archivos que se suben desde una carpeta: el máximo al que una instalación puede
// subir sus propuestas. El tope que rige (8 MiB de fábrica) lo pone el servidor y lo dice al rechazar.
const maxCarpeta = 32 << 20

// ejecutarJig corre el `jig` de la persona en la carpeta y devuelve lo que escribe, también cuando sale mal: con --json el
// motivo va dentro.
func ejecutarJig(ctx context.Context, variable func(string) string, dir string, args ...string) ([]byte, error) {
	bin, err := rutaDeJig(variable)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = entornoJig(ctx)
	if hogar := hogarDeLaCarpeta(variable, dir); hogar != "" {
		cmd.Env = append(cmd.Env, "JIG_HOME="+hogar)
	}
	return cmd.Output()
}

// entornoJig es el del jig que corre jh: habla el idioma de jh, que repite lo que dice. En «jh jig» habla el de la persona.
func entornoJig(ctx context.Context) []string {
	if ctx.Value(claveIngles{}) != nil {
		return append(os.Environ(), "JIG_LANG=en")
	}
	return append(os.Environ(), "JIG_LANG=es")
}

// hogarDeLaCarpeta es el JIG_HOME de una carpeta que dio «jh jig»: jig solo reconoce solas las que cuelgan de ~/.jig. Vacío con
// JIG_HOME ya puesto o fuera de lo que escribe «jh jig»; nunca sale de lo que diga la propia carpeta.
func hogarDeLaCarpeta(variable func(string) string, dir string) string {
	base := variable(variableCarpetaJig)
	if base == "" && variable("HOME") != "" {
		base = filepath.Join(variable("HOME"), "."+terminalid.Nombre+"-jig")
	}
	if base == "" || variable("JIG_HOME") != "" {
		return ""
	}
	real := func(ruta string) string {
		abs, err := filepath.Abs(ruta)
		if err == nil {
			abs, err = filepath.EvalSymlinks(abs)
		}
		if err != nil {
			return ""
		}
		return abs
	}
	base, dir = real(base), real(dir)
	if base == "" || dir == "" {
		return ""
	}
	rel, err := filepath.Rel(base, dir)
	partes := strings.Split(rel, string(filepath.Separator))
	if err != nil || len(partes) < 3 || partes[0] == ".." {
		return ""
	}
	return filepath.Join(base, partes[0], partes[1])
}

// rutaDeJig es el `jig` de la máquina: el del PATH o el de ~/.jig/bin.
func rutaDeJig(variable func(string) string) (string, error) {
	bin, err := exec.LookPath("jig")
	if err == nil {
		return bin, nil
	}
	casa := variable("HOME")
	if casa == "" {
		return "", err
	}
	return exec.LookPath(filepath.Join(casa, ".jig", "bin", "jig"))
}

// preguntarJig corre una orden de jig con --json y deja en `en` su resultado.
func (p *peticion) preguntarJig(dir string, en any, args ...string) error {
	correr := p.e.Jig
	if correr == nil {
		correr = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
			return ejecutarJig(ctx, p.e.Var, dir, args...)
		}
	}
	if p.e.Jig == nil && dir != "" {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return uso("No existe la carpeta «" + linea(dir) + "».")
		}
	}
	salida, errJig := correr(p.ctx, dir, append(args, "--json")...)
	var sinPrograma *exec.Error
	if errors.As(errJig, &sinPrograma) {
		return fallo(salidaOtro, "No encuentro jig en esta máquina (ni en el PATH ni en ~/.jig/bin). Sin jig, los archivos se nombran: --base @N con --poner RUTA o --parche.")
	}
	var r struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(salida, &r) != nil {
		if errJig != nil {
			var salio *exec.ExitError
			if errors.As(errJig, &salio) && len(bytes.TrimSpace(salio.Stderr)) > 0 { // lo que dijo jig dice qué hacer
				return fallo(salidaOtro, "jig no quiso: "+linea(string(bytes.TrimSpace(salio.Stderr))))
			}
			return fallo(salidaOtro, "No se pudo preguntar a jig: comprueba que está instalado y que esa es una carpeta de «jig start».")
		}
		return fallo(salidaOtro, "jig contestó algo que no se entiende.")
	}
	if !r.OK {
		return fallo(salidaOtro, "jig no quiso: "+linea(r.Error.Message))
	}
	if json.Unmarshal(r.Result, en) != nil {
		return fallo(salidaOtro, "jig contestó algo que no se entiende.")
	}
	return nil
}

type archivoSubido struct {
	Path          string `json:"path"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	Delete        bool   `json:"delete,omitempty"`
	Executable    bool   `json:"executable,omitempty"`
}

// deCarpeta arma lo que sube una propuesta desde la carpeta de jig --carpeta: el @N del que partió y sus archivos. rutaAPI es
// la del proyecto de jighub: la carpeta tiene que ser de su mismo proyecto de jig, para no publicar en otro lo que no toca.
func (p *peticion) deCarpeta(rutaAPI string) (uint64, []archivoSubido, error) {
	dir := p.valores["carpeta"]
	var estado struct {
		Path      string            `json:"path"`
		Project   string            `json:"project"`
		TrunkName string            `json:"trunk_name"`
		Conflicts []json.RawMessage `json:"conflicts"`
	}
	if err := p.preguntarJig(dir, &estado, "status"); err != nil {
		return 0, nil, err
	}
	datos, err := p.api(http.MethodGet, rutaAPI, nil, nil)
	if err != nil {
		return 0, nil, err
	}
	var proyecto struct {
		JigProject string `json:"jig_project"`
	}
	if json.Unmarshal(datos, &proyecto) != nil || proyecto.JigProject == "" {
		return 0, nil, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	switch {
	case estado.Project != proyecto.JigProject:
		return 0, nil, uso("Esa carpeta es del proyecto de jig «" + linea(estado.Project) + "» y este es «" + linea(proyecto.JigProject) + "».")
	case estado.TrunkName != "" && estado.TrunkName != "principal":
		return 0, nil, uso("Esa carpeta trabaja sobre el tronco «" + linea(estado.TrunkName) + "»: las propuestas parten de principal.")
	case len(estado.Conflicts) > 0:
		return 0, nil, uso("La carpeta tiene choques sin resolver: resuélvelos con «jig resolve» antes de proponer.")
	}

	var diff struct {
		Label struct {
			Kind   string `json:"kind"`
			BaseTx uint64 `json:"base_tx"`
		} `json:"label"`
		Files []struct {
			Path string `json:"path"`
			Op   string `json:"op"`
			From string `json:"from"`
		} `json:"files"`
	}
	if err := p.preguntarJig(dir, &diff, "diff", "--stat"); err != nil {
		return 0, nil, err
	}
	if diff.Label.Kind != "draft" || diff.Label.BaseTx == 0 {
		return 0, nil, fallo(salidaOtro, "jig no dijo sobre qué cambio está el borrador de la carpeta.")
	}
	if len(diff.Files) == 0 {
		return 0, nil, uso("La carpeta no tiene cambios que proponer.")
	}

	// Root no sale de la carpeta, tampoco por un enlace que apunte fuera.
	raiz, err := os.OpenRoot(estado.Path)
	if err != nil {
		return 0, nil, fallo(salidaOtro, "No se pudo abrir la carpeta que dice jig.")
	}
	defer raiz.Close()

	var subir []archivoSubido
	total := 0
	for _, f := range diff.Files {
		if f.Op == "delete" {
			subir = append(subir, archivoSubido{Path: f.Path, Delete: true})
			continue
		}
		if f.Op == "rename" && f.From != "" && f.From != f.Path {
			subir = append(subir, archivoSubido{Path: f.From, Delete: true})
		}
		contenido, info, err := leerDeCarpeta(raiz, f.Path, maxCarpeta-total)
		if err != nil {
			return 0, nil, err
		}
		if info.IsDir() { // una carpeta vacía: una propuesta no las lleva
			continue
		}
		total += len(contenido)
		a := archivoSubido{Path: f.Path, Executable: info.Mode()&0o111 != 0}
		if utf8.Valid(contenido) && !bytes.ContainsRune(contenido, 0) {
			a.Content = string(contenido)
		} else {
			a.ContentBase64 = base64.StdEncoding.EncodeToString(contenido)
		}
		subir = append(subir, a)
	}
	if len(subir) == 0 {
		return 0, nil, uso("La carpeta no tiene archivos que proponer.")
	}
	// Se dice qué sale de la máquina. Va por la salida de errores para no estropear --json.
	for _, a := range subir {
		que := "sube"
		if a.Delete {
			que = "borra"
		}
		fmt.Fprintf(p.err, "%s %s\n", que, linea(a.Path))
	}
	return diff.Label.BaseTx, subir, nil
}

func leerDeCarpeta(raiz *os.Root, ruta string, queda int) ([]byte, fs.FileInfo, error) {
	nombre := filepath.FromSlash(ruta)
	noSe := fallo(salidaOtro, "No se pudo leer «"+linea(ruta)+"» de la carpeta.")
	info, err := raiz.Lstat(nombre)
	if err != nil {
		return nil, nil, noSe
	}
	if info.IsDir() {
		return nil, info, nil
	}
	if !info.Mode().IsRegular() {
		return nil, nil, uso("«" + linea(ruta) + "» no es un archivo corriente (¿un enlace?): una propuesta no lo lleva.")
	}
	f, err := raiz.Open(nombre)
	if err != nil {
		return nil, nil, noSe
	}
	defer f.Close()
	contenido, err := io.ReadAll(io.LimitReader(f, int64(queda)+1))
	if err != nil {
		return nil, nil, noSe
	}
	if len(contenido) > queda {
		return nil, nil, uso(fmt.Sprintf("Lo que cambió la carpeta pesa más de %d MiB.", maxCarpeta>>20))
	}
	return contenido, info, nil
}
