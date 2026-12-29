package terminal

// El tronco de jighub visto desde git, en la máquina de la persona. «jig git export» lo deja en un repositorio espejo dentro
// de la carpeta de git (nada del árbol de trabajo) y de ahí se trae a la referencia «jighub/main». Sus confirmaciones no
// tienen los mismos identificadores que las tuyas (la primera es el proyecto vacío), así que se emparejan por autor, fechas y
// mensaje, que jig guarda tal cual.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const (
	refTronco      = "refs/jighub/main"
	archivoMemoria = "subida.json"

	marcaTraida = "(cherry picked from commit " // la que escribe «git cherry-pick -x», y «jh bajar --git»
	marcaOrigen = "Jighub-Origen: "             // en jig: la confirmación tuya hasta la que llega un cambio que junta varias
)

// entornoGit es el del programa sin lo que apuntaría git a otro repositorio (un gancho de git lo trae puesto).
func entornoGit(mas ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		if n, _, _ := strings.Cut(v, "="); n != "GIT_DIR" && n != "GIT_WORK_TREE" && n != "GIT_INDEX_FILE" {
			env = append(env, v)
		}
	}
	return append(env, mas...)
}

// gitCon corre git en dir con esas variables de más y esa entrada. El error lleva lo que git dijo.
func gitCon(ctx context.Context, dir string, env []string, entrada string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.precomposeunicode=false"}, argumentosGit(dir, args...)...)...)
	cmd.Env = entornoGit(env...)
	if entrada != "" {
		cmd.Stdin = strings.NewReader(entrada)
	}
	out, err := cmd.Output()
	var sale *exec.ExitError
	if errors.As(err, &sale) {
		err = fmt.Errorf("git %s: %s: %w", args[0], linea(string(sale.Stderr)), err)
	}
	return string(out), err
}

// recuerdo es a qué proyecto y desde qué rama subió esta copia. Vive en la carpeta de git: no viaja con el repositorio.
type recuerdo struct {
	Org    string `json:"org"`
	Nombre string `json:"name"`
	Rama   string `json:"branch,omitempty"`
}

func leerRecuerdos(r repoLocal) map[string]recuerdo {
	m := map[string]recuerdo{}
	if raw, err := os.ReadFile(filepath.Join(r.comun, "jighub", archivoMemoria)); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

// recordar apunta, por servidor de jig, dónde va esta copia. Si no se puede escribir, la próxima vez habrá que decirlo.
func recordar(r repoLocal, remoto string, nuevo recuerdo) {
	m := leerRecuerdos(r)
	if nuevo.Rama == "" {
		nuevo.Rama = m[remoto].Rama
	}
	m[remoto] = nuevo
	raw, err := json.MarshalIndent(m, "", "  ")
	dir := filepath.Join(r.comun, "jighub")
	if err == nil && os.MkdirAll(dir, 0o700) == nil {
		_ = os.WriteFile(filepath.Join(dir, archivoMemoria), raw, 0o600)
	}
}

type confirmacion struct {
	sha, arbol               string
	padres                   []string
	autor, correo, fecha     string
	quien, suCorreo, suFecha string
	mensaje                  string
}

// clave es la confirmación sin su sitio en la historia: la misma a los dos lados aunque cambie el identificador.
func (c confirmacion) clave() string {
	return strings.Join([]string{c.autor, c.correo, c.fecha, c.quien, c.suCorreo, c.suFecha, strings.TrimSpace(c.mensaje)}, "\x00")
}

// autoria es lo que un rebase o un cherry-pick conservan: quién la escribió, cuándo y el mensaje.
func (c confirmacion) autoria() string {
	var mensaje strings.Builder
	for l := range strings.Lines(c.mensaje) {
		if !strings.HasPrefix(strings.TrimSpace(l), marcaTraida) {
			mensaje.WriteString(l)
		}
	}
	return strings.Join([]string{c.autor, c.correo, c.fecha, strings.TrimSpace(mensaje.String())}, "\x00")
}

// traidas son las confirmaciones de las que salió con cherry-pick.
func (c confirmacion) traidas() []string {
	var v []string
	for l := range strings.Lines(c.mensaje) {
		if resto, ok := strings.CutPrefix(strings.TrimSpace(l), marcaTraida); ok {
			v = append(v, strings.TrimSuffix(resto, ")"))
		}
	}
	return v
}

// nota es el valor de la última línea «clave: valor» del mensaje.
func (c confirmacion) nota(clave string) string {
	v := ""
	for l := range strings.Lines(c.mensaje) {
		if resto, ok := strings.CutPrefix(strings.TrimSpace(l), clave); ok {
			v = strings.TrimSpace(resto)
		}
	}
	return v
}

func (c confirmacion) titulo() string {
	t, _, _ := strings.Cut(strings.TrimSpace(c.mensaje), "\n")
	return linea(t)
}

const camposDeConfirmacion = 10

// leerHistoria son las confirmaciones que dan los argumentos de «git log», en el orden en que las da.
func leerHistoria(ctx context.Context, dir string, args ...string) ([]confirmacion, error) {
	cmd := exec.CommandContext(ctx, "git", argumentosGit(dir, append([]string{"log", "-z", "--no-show-signature", "--date=raw",
		"--format=%H%x00%T%x00%P%x00%an%x00%ae%x00%ad%x00%cn%x00%ce%x00%cd%x00%B"}, args...)...)...)
	cmd.Env = entornoGit()
	salen, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var v []confirmacion
	var f []string
	sc := porNulos(salen)
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		if f = append(f, sc.Text()); len(f) < camposDeConfirmacion {
			continue
		}
		v = append(v, confirmacion{sha: f[0], arbol: f[1], padres: strings.Fields(f[2]), autor: f[3], correo: f[4], fecha: f[5],
			quien: f[6], suCorreo: f[7], suFecha: f[8], mensaje: f[9]})
		f = f[:0]
	}
	errLeer := sc.Err()
	_, _ = io.Copy(io.Discard, salen)
	return v, errors.Join(errLeer, cmd.Wait())
}

// rutaEspejo es la del espejo de ese proyecto de ese servidor.
func rutaEspejo(r repoLocal, remoto, proyecto string) string {
	suma := sha256.Sum256([]byte(remoto + "\x00" + proyecto))
	return filepath.Join(r.comun, "jighub", proyecto+"-"+hex.EncodeToString(suma[:4])+".git")
}

// traerTronco pone al día el espejo y «jighub/main». Solo añade objetos y esa referencia: no toca ramas ni archivos.
func (p *peticion) traerTronco(r repoLocal, remoto, proyecto string) (string, error) {
	espejo := rutaEspejo(r, remoto, proyecto)
	exportar := func() error {
		if _, err := os.Stat(filepath.Join(espejo, "HEAD")); err != nil {
			if err := os.MkdirAll(espejo, 0o700); err != nil {
				return err
			}
			// Del formato de tu repositorio (SHA-1 o SHA-256): git no trae de uno a otro. Se dice siempre, que Git 3
			// trae otros valores de fábrica.
			formato, err := gitCon(p.ctx, r.raiz, nil, "", "rev-parse", "--show-object-format")
			if err != nil {
				return err
			}
			if _, err := gitCon(p.ctx, espejo, []string{"GIT_DEFAULT_REF_FORMAT=files"}, "", "init", "-q", "--bare", "--object-format="+strings.TrimSpace(formato)); err != nil {
				return err
			}
			if _, err := gitCon(p.ctx, espejo, nil, "", "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
				return err
			}
		}
		_, err := p.jigConAvance(p.tr("trayendo la historia de jighub"), "--server", remoto, "--project", proyecto, "git", "export", espejo)
		return err
	}
	err := exportar()
	if motivoDeJig(err) == jigNoEsEspejo { // el proyecto se rehízo: el espejo es nuestro, se rehace
		if err = os.RemoveAll(espejo); err == nil {
			err = exportar()
		}
	}
	if err != nil {
		return "", fallo(salidaOtro, "jig no dio la historia del proyecto: "+err.Error())
	}
	if _, err := gitCon(p.ctx, r.raiz, nil, "", "fetch", "-q", "--no-tags", "--no-write-fetch-head", espejo, "+refs/heads/main:"+refTronco); err != nil {
		return "", fallo(salidaOtro, "No se pudo traer el tronco al repositorio: "+err.Error())
	}
	return espejo, nil
}

// soloSubmodulos dice si entre las dos confirmaciones solo cambió a qué apunta algún submódulo: eso jig no lo guarda.
func soloSubmodulos(ctx context.Context, raiz, de, a string) bool {
	cambios, err := diferencias(ctx, raiz, de, a)
	return err == nil && len(cambios) == 0
}

// diferencia es un archivo que cambia: «modo blob» antes y después, «» si no está. Los submódulos no cuentan. La ruta va en
// NFC, que es como la guarda jig: tu git puede tenerla en NFD (macOS) y sigue siendo el mismo archivo.
type diferencia struct{ ruta, antes, despues string }

func diferencias(ctx context.Context, dir, de, a string) ([]diferencia, error) {
	out, err := gitCon(ctx, dir, nil, "", "diff-tree", "-r", "-z", "--no-renames", "--no-abbrev", de, a)
	if err != nil {
		return nil, err
	}
	var v []diferencia
	puesta := map[string]int{}
	partes := strings.Split(out, "\x00")
	for i := 0; i+1 < len(partes); i += 2 {
		f := strings.Fields(strings.TrimPrefix(partes[i], ":"))
		if len(f) != 5 {
			return nil, errors.New("git diff-tree no se entiende")
		}
		entrada := func(modo, blob string) string {
			if modo == "000000" || modo == "160000" {
				return ""
			}
			return modo + " " + blob
		}
		d := diferencia{ruta: norm.NFC.String(partes[i+1]), antes: entrada(f[0], f[2]), despues: entrada(f[1], f[3])}
		// Renombrar solo la forma del nombre sale como quitar uno y poner otro: es una sola diferencia.
		if n, ya := puesta[d.ruta]; ya {
			v[n].antes, v[n].despues = cmp.Or(v[n].antes, d.antes), cmp.Or(v[n].despues, d.despues)
			continue
		}
		puesta[d.ruta] = len(v)
		v = append(v, d)
	}
	return slices.DeleteFunc(v, func(d diferencia) bool { return d.antes == d.despues }), nil
}
