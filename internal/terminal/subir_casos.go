package terminal

// Lo que puede tener de raro el repositorio de «jh subir»: cada caso funciona o dice la orden que lo arregla. Nada de aquí
// toca el repositorio de la persona.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type repoLocal struct {
	raiz, ref, sha string
	rama           string // la de ref, sin «refs/heads/»
	principal      string // la rama principal del repositorio; «» si no se sabe
	ramas          []string
	comun          string // la carpeta de git que comparten las copias de trabajo
	desnudo        bool
	superficial    bool
	// repetir son las banderas de destino que hay que volver a escribir en cada «jh subir» que se proponga; dueno, solo las
	// que valen para subir otra cosa (un submódulo, otra rama) al mismo sitio.
	repetir, dueno string
}

func abrirRepo(ctx context.Context, carpeta, rama string, destino ...string) (repoLocal, error) {
	r := repoLocal{repetir: strings.Join(destino, "")}
	abs, err := filepath.Abs(carpeta)
	if st, errSt := os.Stat(abs); err != nil || errSt != nil || !st.IsDir() {
		return r, uso("«" + linea(carpeta) + "» no es una carpeta.")
	}
	if strings.HasPrefix(rama, "-") {
		return r, uso("--rama es el nombre de una rama.")
	}
	x := citar(carpeta)
	r.raiz = abs
	if _, err := salidaGit(ctx, abs, "rev-parse", "--git-dir"); err != nil {
		return r, noEsRepo(abs, x, r.repetir, err)
	}
	bare, _ := salidaGit(ctx, abs, "rev-parse", "--is-bare-repository")
	r.desnudo = bare == "true"
	if !r.desnudo {
		if top, err := salidaGit(ctx, abs, "rev-parse", "--show-toplevel"); err == nil && top != "" {
			if !mismaCarpeta(top, abs) {
				// Dentro de otro repositorio (quizá el de la carpeta personal) se subiría todo aquel: eso se pide por su nombre.
				return r, uso("«" + linea(carpeta) + "» está dentro del repositorio de «" + linea(top) + "»: se subiría ese entero.\n" +
					"Si es lo que quieres:\n  jh subir " + citar(top) + r.repetir + "\n" +
					"Si quieres solo esta carpeta, hazla un repositorio propio:\n  " + pasosDeRepoNuevo(x, r.repetir))
			}
			r.raiz = top
		}
	}
	comun, err := salidaGit(ctx, r.raiz, "rev-parse", "--git-common-dir")
	gitDir, errDir := salidaGit(ctx, r.raiz, "rev-parse", "--absolute-git-dir")
	if err != nil || errDir != nil {
		return r, fallo(salidaOtro, "No se pudo leer el repositorio.")
	}
	if !filepath.IsAbs(comun) {
		comun = filepath.Join(r.raiz, comun)
	}
	r.comun = filepath.Clean(comun)
	if rama == "" {
		for _, medias := range []string{"rebase-merge", "rebase-apply", "BISECT_LOG"} {
			if _, err := os.Stat(filepath.Join(gitDir, medias)); err == nil {
				return r, uso("Hay un rebase o un bisect a medias y HEAD no es tu rama. Termínalo (git -C " + x + " rebase --continue), déjalo (git -C " +
					x + " rebase --abort, o git -C " + x + " bisect reset) o di la rama: jh subir " + x + " --rama NOMBRE" + r.repetir)
			}
		}
	}
	somero, err := salidaGit(ctx, r.raiz, "rev-parse", "--is-shallow-repository")
	r.superficial = err == nil && somero == "true"
	if alguna, err := salidaGit(ctx, r.raiz, "rev-list", "-n", "1", "--all", "--"); err == nil && alguna == "" {
		return r, uso("No hay confirmaciones que subir: el repositorio está vacío. Haz la primera y repite:\n  git -C " + x +
			" add -A\n  git -C " + x + " commit -m 'Primera versión'\n  jh subir " + x + r.repetir)
	}
	ramas, _ := salidaGit(ctx, r.raiz, "for-each-ref", "--format=%(refname:short)", "refs/heads/")
	lista := strings.Fields(ramas)
	switch {
	case rama != "":
		r.ref = "refs/heads/" + rama
	default:
		if r.ref, err = salidaGit(ctx, r.raiz, "symbolic-ref", "-q", "HEAD"); err != nil {
			corto, _ := salidaGit(ctx, r.raiz, "rev-parse", "--short", "HEAD")
			ejemplo := ramaPrincipal(ctx, r.raiz, lista)
			if ejemplo == "" {
				ejemplo = "main"
				if len(lista) > 0 {
					ejemplo = lista[0]
				}
			}
			return r, uso("HEAD está suelto en " + linea(corto) + " (no estás en ninguna rama): di qué subir.\n" +
				"Una de tus ramas:\n  jh subir " + x + " --rama " + citar(ejemplo) + r.repetir + "\n" +
				"Justo lo que ves:\n  git -C " + x + " switch -c mi-rama\n  jh subir " + x + " --rama mi-rama" + r.repetir)
		}
	}
	r.rama = strings.TrimPrefix(r.ref, "refs/heads/")
	if r.sha, err = salidaGit(ctx, r.raiz, "rev-parse", "--verify", "--quiet", r.ref+"^{commit}"); err != nil || r.sha == "" {
		if len(lista) == 0 {
			return r, uso("No hay confirmaciones que subir: la rama «" + linea(r.rama) + "» está vacía y no hay otra.")
		}
		return r, uso("No hay confirmaciones que subir: la rama «" + linea(r.rama) + "» no existe o está vacía. Las que hay: " +
			linea(algunas(lista, 10)) + ". Di cuál: jh subir " + x + " --rama " + citar(lista[0]) + r.repetir)
	}
	r.principal, r.ramas = ramaPrincipal(ctx, r.raiz, lista), lista
	return r, nil
}

func noEsRepo(abs, x, repetir string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fallo(salidaOtro, "Falta git en esta máquina: instálalo y repite.")
	}
	if _, errJig := os.Stat(filepath.Join(abs, ".jig", "folder.json")); errJig == nil {
		return uso("Es una carpeta de trabajo de jig, no un repositorio de git: lo que hagas en ella entra con «jig land \"por qué\"».")
	}
	var sale *exec.ExitError
	if errors.As(err, &sale) && strings.Contains(string(sale.Stderr), "dubious ownership") {
		return uso("git no se fía de esta carpeta porque es de otro usuario. Si es tuya:\n  git config --global --add safe.directory " + citar(abs))
	}
	return uso("La carpeta no es un repositorio de git. Para subirla no hace falta:\n  jh subir " + x + repetir)
}

func pasosDeRepoNuevo(x, repetir string) string {
	return "git -C " + x + " init\n  git -C " + x + " add -A\n  git -C " + x + " commit -m 'Primera versión'\n  jh subir " + x + repetir
}

func mismaCarpeta(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// ramaPrincipal es la que señala «origin», y si no «main» o «master».
func ramaPrincipal(ctx context.Context, raiz string, ramas []string) string {
	origen, err := salidaGit(ctx, raiz, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	candidatas := []string{"main", "master"}
	if err == nil {
		candidatas = slices.Insert(candidatas, 0, strings.TrimPrefix(origen, "refs/remotes/origin/"))
	}
	for _, c := range candidatas {
		if slices.Contains(ramas, c) {
			return c
		}
	}
	return ""
}

// nombreDeRepo es el de la carpeta del repositorio, no el de la copia de trabajo en la que se está.
func nombreDeRepo(r repoLocal) string {
	if filepath.Base(r.comun) == ".git" {
		return filepath.Base(filepath.Dir(r.comun))
	}
	return strings.TrimSuffix(filepath.Base(r.raiz), ".git")
}

func algunas(v []string, n int) string {
	s := linea(strings.Join(v[:min(len(v), n)], ", "))
	if len(v) > n {
		s += fmt.Sprintf(" y %d más", len(v)-n)
	}
	return s
}

// arbolPunta es lo que hay en la confirmación que se sube.
type arbolPunta struct {
	archivos        int64
	submodulos, lfs []string
}

const (
	maxPunteroLFS = 1024
	cabeceraLFS   = "version https://git-lfs.github.com/spec/"
)

func mirarArbol(ctx context.Context, r repoLocal) (arbolPunta, error) {
	var a arbolPunta
	cmd := exec.CommandContext(ctx, "git", "-C", r.raiz, "ls-tree", "-r", "-l", "-z", "--full-tree", r.sha)
	salen, err := cmd.StdoutPipe()
	if err != nil {
		return a, err
	}
	if err := cmd.Start(); err != nil {
		return a, err
	}
	var pedidos bytes.Buffer
	var nombres []string
	sc := porNulos(salen)
	for sc.Scan() {
		meta, ruta, ok := strings.Cut(sc.Text(), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			continue
		}
		if f[0] == "160000" {
			a.submodulos = append(a.submodulos, ruta)
			continue
		}
		a.archivos++
		if n, err := strconv.Atoi(f[3]); err == nil && f[0] != "120000" && n > len(cabeceraLFS) && n < maxPunteroLFS {
			pedidos.WriteString(f[2] + "\n")
			nombres = append(nombres, ruta)
		}
	}
	errLeer := sc.Err()
	_, _ = io.Copy(io.Discard, salen)
	if err := errors.Join(errLeer, cmd.Wait()); err != nil || len(nombres) == 0 {
		return a, err
	}
	ver := exec.CommandContext(ctx, "git", "-C", r.raiz, "cat-file", "--batch")
	ver.Stdin = &pedidos
	contenidos, err := ver.StdoutPipe()
	if err != nil {
		return a, err
	}
	if err := ver.Start(); err != nil {
		return a, err
	}
	br := bufio.NewReader(contenidos)
	for _, ruta := range nombres {
		cab, err := br.ReadString('\n')
		f := strings.Fields(cab)
		if err != nil || len(f) != 3 {
			break
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || n >= maxPunteroLFS {
			break
		}
		cuerpo := make([]byte, n+1)
		if _, err := io.ReadFull(br, cuerpo); err != nil {
			break
		}
		if bytes.HasPrefix(cuerpo, []byte(cabeceraLFS)) {
			a.lfs = append(a.lfs, ruta)
		}
	}
	_, _ = io.Copy(io.Discard, br)
	return a, ver.Wait()
}

// porNulos lee las salidas «-z» de git, con las rutas tal cual son.
func porNulos(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	sc.Split(func(datos []byte, fin bool) (int, []byte, error) {
		if i := bytes.IndexByte(datos, 0); i >= 0 {
			return i + 1, datos[:i], nil
		}
		if fin && len(datos) > 0 {
			return len(datos), datos, nil
		}
		return 0, nil, nil
	})
	return sc
}

// avisosDelRepo es lo que conviene saber de lo que se sube y de lo que se queda: nada de esto impide subir.
func avisosDelRepo(ctx context.Context, r repoLocal, a arbolPunta) []string {
	var avisos []string
	x := citar(r.raiz)
	if fuera, err := salidaGit(ctx, r.raiz, "for-each-ref", "--no-merged="+r.sha, "--format=%(refname:short)", "refs/heads/"); err == nil && fuera != "" {
		ramas := strings.Fields(fuera)
		avisos = append(avisos, fmt.Sprintf("Solo se sube la rama %s. Quedan fuera ramas con trabajo propio: %s. Para meter una, júntala antes (git -C %s merge %s) y repite; o súbela aparte: jh subir %s --rama %s --nombre %s%s",
			r.rama, algunas(ramas, 6), x, citar(ramas[0]), x, citar(ramas[0]), citar(nombreDeRepo(r)+"-rama"), r.dueno))
	}
	if etiquetas, err := salidaGit(ctx, r.raiz, "for-each-ref", "--count=1", "--format=%(refname:short)", "refs/tags/"); err == nil && etiquetas != "" {
		avisos = append(avisos, "Las etiquetas de git no se suben. Las que tienen versión publicada en la otra forja llegan con «jh migrar … --piezas releases»; "+
			"las demás se ponen con «jh marcador crear <org/proyecto> <nombre> --cambio @N --motivo T».")
	}
	if actual, err := salidaGit(ctx, r.raiz, "symbolic-ref", "-q", "HEAD"); !r.desnudo && err == nil && actual == r.ref {
		if cambiados, nuevos := sinConfirmar(ctx, r.raiz); cambiados+nuevos > 0 {
			avisos = append(avisos, fmt.Sprintf("Lo que no está confirmado no se sube (%d cambiados, %d nuevos). Para incluirlo: git -C %s add -A && git -C %s commit -m 'por qué', y repite.",
				cambiados, nuevos, x, x))
		}
	}
	if n := len(a.submodulos); n > 0 {
		sub := citar(filepath.Join(r.raiz, a.submodulos[0])) // recién traído queda sin rama, por eso se le pone una
		avisos = append(avisos, fmt.Sprintf("Submódulos (%d): jighub no tiene su contenido, siguen solo en tu git (%s). Para tener el código de uno, súbelo como proyecto aparte: git -C %s submodule update --init && git -C %s switch -c jighub && jh subir %s --rama jighub%s",
			n, algunas(a.submodulos, 6), x, sub, sub, r.dueno))
	}
	if n := len(a.lfs); n > 0 {
		var patrones []string
		if atributos, err := salidaGit(ctx, r.raiz, "cat-file", "blob", r.sha+":.gitattributes"); err == nil {
			for l := range strings.Lines(atributos) {
				if f := strings.Fields(l); len(f) > 1 && slices.Contains(f[1:], "filter=lfs") {
					patrones = append(patrones, citar(f[0]))
				}
			}
		}
		que := strings.Join(patrones, " ")
		if que == "" {
			que = "PATRÓN (los de .gitattributes)"
		}
		avisos = append(avisos, fmt.Sprintf("Archivos de Git LFS (%d): se sube el puntero, no el contenido (%s). Para que jighub tenga el contenido, sin reescribir historia:\n    git -C %s lfs pull\n    git -C %s lfs untrack %s\n    git -C %s add --renormalize .\n    git -C %s commit -am 'Contenido fuera de LFS'\n    jh subir %s%s",
			n, algunas(a.lfs, 6), x, x, que, x, x, x, r.repetir))
	}
	return avisos
}

// sinConfirmar cuenta los archivos cambiados y los nuevos de la copia de trabajo.
func sinConfirmar(ctx context.Context, raiz string) (cambiados, nuevos int) {
	out, err := exec.CommandContext(ctx, "git", "-C", raiz, "status", "--porcelain", "-z", "--no-renames").Output()
	if err != nil {
		return 0, 0
	}
	for e := range strings.SplitSeq(string(out), "\x00") {
		switch {
		case e == "":
		case strings.HasPrefix(e, "??"):
			nuevos++
		default:
			cambiados++
		}
	}
	return cambiados, nuevos
}

// citarExacto es citar para una ruta que no se puede copiar a ojo (letras con acentos en dos formas, bytes sueltos): va
// byte a byte, como la entienden bash y zsh.
func citarExacto(v string) string {
	if utf8.ValidString(v) && !strings.ContainsFunc(v, func(c rune) bool { return c < ' ' || c >= 0x7f }) {
		return citar(v)
	}
	var b strings.Builder
	b.WriteString("$'")
	for _, c := range []byte(v) {
		switch {
		case c == '\\' || c == '\'':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c >= 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
