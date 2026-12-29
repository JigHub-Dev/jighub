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
	"net/url"
	"os"
	"os/exec"
	"path"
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
		if direccion, nombre, ok := direccionDeGit(carpeta); ok && errSt != nil {
			return r, uso("Eso es una dirección, no una carpeta de tu máquina: se sube desde un clon. Clónalo y sube la carpeta:\n  git clone " +
				citar(direccion) + " " + citar(nombre) + "\n  jh subir " + citar(nombre) + r.repetir)
		}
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

// direccionDeGit reconoce la dirección de un repositorio donde va una carpeta, y la devuelve sin contraseña ni token junto
// al nombre de la carpeta que dejaría «git clone». El usuario de ssh sí se queda: sin él no se entra.
func direccionDeGit(v string) (direccion, nombre string, ok bool) {
	ruta := ""
	if m := reRemotoURL.FindStringSubmatch(v); m != nil {
		u, err := url.Parse(v)
		if err != nil {
			return "", "", false
		}
		if u.User != nil && u.Scheme == "ssh" {
			u.User = url.User(u.User.Username())
		} else {
			u.User = nil
		}
		u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
		direccion, ruta = u.String(), u.Path
	} else if m := reRemotoSCP.FindStringSubmatch(v); m != nil && !strings.Contains(v, "://") && (strings.Contains(v, "@") || strings.Contains(m[1], ".")) {
		direccion, ruta = v, m[2]
	} else {
		return "", "", false
	}
	nombre = strings.TrimSuffix(path.Base(strings.Trim(ruta, "/")), ".git")
	if nombre == "" || nombre == "." || nombre == ".." || nombre == "/" || strings.HasPrefix(nombre, "-") {
		nombre = "repositorio"
	}
	return linea(direccion), linea(nombre), true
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
	lfsPesos        []int64 // el tamaño que declara cada puntero de lfs; 0 si no lo dice
}

const (
	maxPunteroLFS = 1024
	cabeceraLFS   = "version https://git-lfs.github.com/spec/"
)

func mirarArbol(ctx context.Context, r repoLocal) (arbolPunta, error) {
	var a arbolPunta
	cmd := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "ls-tree", "-r", "-l", "-z", "--full-tree", r.sha)...)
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
	ver := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "cat-file", "--batch")...)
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
			var peso int64
			if _, resto, hay := bytes.Cut(cuerpo[:n], []byte("\nsize ")); hay {
				digitos, _, _ := bytes.Cut(resto, []byte("\n"))
				peso, _ = strconv.ParseInt(string(digitos), 10, 64)
			}
			a.lfs, a.lfsPesos = append(a.lfs, ruta), append(a.lfsPesos, peso)
		}
	}
	_, _ = io.Copy(io.Discard, br)
	return a, ver.Wait()
}

// enlaceQueSale es uno que jig no guarda: apunta fuera del proyecto, o hace de archivo de ignorar.
type enlaceQueSale struct{ ruta, destino string }

func noAdmiteEnlace(ruta, destino string) bool {
	switch path.Base(ruta) {
	case ".gitignore", ".ignore", ".jigignore":
		return true
	}
	if path.IsAbs(destino) {
		return true
	}
	llega := path.Join(path.Dir(ruta), destino)
	return llega == ".." || strings.HasPrefix(llega, "../")
}

const cabezaDeEnlaces = "Enlaces simbólicos que salen del proyecto"

// avisoDeEnlaces los nombra antes de subir. No impide: un jig reciente los deja fuera; uno anterior rechaza la subida, y
// para ese caso va la orden que los quita todos de una vez.
func avisoDeEnlaces(r repoLocal, enlaces []enlaceQueSale) string {
	var nombres, rutas []string
	for _, e := range enlaces[:min(len(enlaces), maxEnReceta)] {
		nombres = append(nombres, linea(citarExacto(e.ruta))+" → "+linea(citarExacto(e.destino)))
		rutas = append(rutas, "--path "+citarExacto(e.ruta))
	}
	if resto := len(enlaces) - len(nombres); resto > 0 {
		nombres = append(nombres, fmt.Sprintf("y %d más", resto))
	}
	return cabezaDeEnlaces + " (no llegan a jighub): " + strings.Join(nombres, "; ") +
		". Si jig rechaza la subida por ellos, quítalos de toda la historia y repite: git -C " + citar(r.raiz) +
		" filter-repo --force --invert-paths " + strings.Join(rutas, " ")
}

// enlacesQueSalen lee a dónde apunta cada enlace (su contenido en git) y da los que jig rechaza, cada ruta una vez.
func enlacesQueSalen(ctx context.Context, r repoLocal, enlaces [][2]string) ([]enlaceQueSale, error) {
	if len(enlaces) == 0 {
		return nil, nil
	}
	var pedidos bytes.Buffer
	for _, e := range enlaces {
		pedidos.WriteString(e[0] + "\n")
	}
	ver := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "cat-file", "--batch")...)
	ver.Stdin = &pedidos
	out, err := ver.Output()
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(bytes.NewReader(out))
	var salen []enlaceQueSale
	dichas := map[string]bool{}
	for _, e := range enlaces {
		cab, err := br.ReadString('\n')
		f := strings.Fields(cab)
		if err != nil || len(f) != 3 {
			return nil, errors.New("git cat-file no se entiende")
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || n > len(out) {
			return nil, errors.New("git cat-file no se entiende")
		}
		cuerpo := make([]byte, n+1)
		if _, err := io.ReadFull(br, cuerpo); err != nil {
			return nil, err
		}
		if destino := string(cuerpo[:n]); !dichas[e[1]] && noAdmiteEnlace(e[1], destino) {
			dichas[e[1]] = true
			salen = append(salen, enlaceQueSale{e[1], destino})
		}
	}
	return salen, nil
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
func avisosDelRepo(ctx context.Context, r repoLocal, a arbolPunta, maxArchivo int64) []string {
	var avisos []string
	x := citar(r.raiz)
	if fuera, err := salidaGit(ctx, r.raiz, "for-each-ref", "--no-merged="+r.sha, "--format=%(refname:short)", "refs/heads/"); err == nil && fuera != "" {
		ramas := strings.Fields(fuera)
		avisos = append(avisos, fmt.Sprintf("Solo se sube la rama %s. Quedan fuera ramas con trabajo propio: %s. Para meter una, júntala antes (git -C %s merge %s) y repite; o súbela aparte: jh subir %s --rama %s --nombre %s%s",
			r.rama, algunas(ramas, 6), x, citar(ramas[0]), x, citar(ramas[0]), citar(nombreDeRepo(r)+"-rama"), r.dueno))
	}
	if etiquetas, err := salidaGit(ctx, r.raiz, "for-each-ref", "--count=1", "--format=%(refname:short)", "refs/tags/"); err == nil && etiquetas != "" {
		avisos = append(avisos, "Las etiquetas de git quedan como marcadores en su @N tras subir; las que no puedan, se nombran al terminar. "+
			"Sus versiones, con notas y adjuntos, se traen con «jh migrar … --piezas releases».")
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
	if len(a.lfs) > 0 {
		avisos = append(avisos, avisoDeLFS(ctx, r, a, maxArchivo))
	}
	return avisos
}

// avisoDeLFS nombra los punteros y da las órdenes para que entre el contenido de los que caben; los que pasan del tope
// (0: no se sabe) siguen como punteros, porque sobre un proyecto con historia uno solo rechazaría la subida entera.
func avisoDeLFS(ctx context.Context, r repoLocal, a arbolPunta, maxArchivo int64) string {
	x := citar(r.raiz)
	var grandes, nombres []string
	for i, ruta := range a.lfs {
		if maxArchivo > 0 && a.lfsPesos[i] > maxArchivo {
			grandes = append(grandes, citarExacto(ruta))
			nombres = append(nombres, fmt.Sprintf("%s (%d MiB)", ruta, (a.lfsPesos[i]+1<<20-1)>>20))
		}
	}
	msg := fmt.Sprintf("Archivos de Git LFS (%d): se sube el puntero, no el contenido (%s).", len(a.lfs), algunas(a.lfs, 6))
	if len(grandes) > 0 {
		msg += fmt.Sprintf(" No caben en jighub (máximo %d MiB por archivo) y se quedan como puntero: %s. Si hacen falta, van como adjuntos de una versión («jh version subir», hasta 256 MiB cada uno).", maxArchivo>>20, algunas(nombres, 6))
		if len(grandes) == len(a.lfs) {
			return msg
		}
	}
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
	// Sin «lfs install», «lfs pull» no escribe nada en un clon recién hecho y la receta confirmaría los mismos punteros.
	ordenes := []string{"lfs install --local", "lfs pull", "lfs untrack " + que}
	cual := "el contenido"
	if len(grandes) > 0 {
		cual = "el de los demás"
		ordenes = append(ordenes, "lfs track --filename "+strings.Join(grandes, " "), "add .gitattributes")
	}
	ordenes = append(ordenes, "add --renormalize .", "commit -am 'Contenido fuera de LFS'")
	msg += " Para que jighub tenga " + cual + ", sin reescribir historia (hace falta git-lfs, https://git-lfs.com):"
	for _, o := range ordenes {
		msg += "\n    git -C " + x + " " + o
	}
	return msg + "\n    jh subir " + x + r.repetir
}

// yaDicho son los principios de los avisos que «jig git upload» escribe de lo que jh ya avisó antes de subir, con los
// nombres y cómo arreglarlo: no se repiten. Los que jh no ve (LFS declarado sin ningún puntero) pasan.
func (a arbolPunta) yaDicho() []string {
	var v []string
	if len(a.submodulos) > 0 {
		v = append(v, "AVISO: los submódulos no se suben", "WARNING: submodules are not uploaded")
	}
	if len(a.lfs) > 0 {
		v = append(v, "AVISO: de los archivos de Git LFS", "WARNING: of Git LFS files")
	}
	return v
}

// sinConfirmar cuenta los archivos cambiados y los nuevos de la copia de trabajo.
func sinConfirmar(ctx context.Context, raiz string) (cambiados, nuevos int) {
	out, err := exec.CommandContext(ctx, "git", argumentosGit(raiz, "status", "--porcelain", "-z", "--no-renames")...).Output()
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
