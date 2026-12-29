package terminal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/reglaclaves"
	"jighub/internal/terminalid"
)

// `jh subir <carpeta>`: con jig o sin historia va por «jig push» (subir_jig.go). Con git, lo de aquí:
// crea el proyecto y le sube el repositorio de git de esa carpeta con «jig git upload»; si ya se subió,
// manda solo lo nuevo (subir_estado.go; lo contrario es «jh bajar --git», bajar_repo.go). Antes mira los
// topes en la historia que se sube (leyéndola a medida, sin guardarla) y si algo no cabe no crea nada. jig corre aparte, sin
// shell y con su propia sesión: la de jh no sale de este programa.

var (
	reProyectoJig = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	reRemotoJig   = regexp.MustCompile(`^https://[A-Za-z0-9\[][A-Za-z0-9.:\[\]-]*$`)
)

// topesSubida es la respuesta de GET /api/v1/user/upload. 0 en un tope: no se sabe o no lo hay.
type topesSubida struct {
	Remoto         string `json:"jig_remote"`
	Personal       string `json:"personal_org"`
	Subida         int64  `json:"max_upload_bytes"` // solo cuenta si la historia va empaquetada (ajustarTopes)
	Archivo        int64  `json:"max_file_bytes"`
	Archivos       int64  `json:"max_files"`
	Confirmaciones int64  `json:"max_commits"`
	DejaFuera      bool   `json:"leaves_out"`
	JigAgente      bool   `json:"jig_agent"` // si «jh jig» está encendido
}

// salidaGit corre git en dir, sin shell, y devuelve lo que escribe sin los espacios de los lados.
func salidaGit(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", argumentosGit(dir, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// rutasVistas cuenta rutas distintas sin guardarlas todas.
type rutasVistas struct {
	vistas map[string]bool
	orden  []string
}

const maxVistas = 1000

func (v *rutasVistas) anota(ruta string) {
	if v.vistas[ruta] || len(v.orden) >= maxVistas {
		return
	}
	if v.vistas == nil {
		v.vistas = map[string]bool{}
	}
	v.vistas[ruta] = true
	v.orden = append(v.orden, ruta)
}

func (v *rutasVistas) texto() string {
	n := len(v.orden)
	s := linea(strings.Join(v.orden[:min(n, 10)], ", "))
	if n >= maxVistas {
		return s + fmt.Sprintf(" (y otras; %d o más en total)", n)
	}
	if n > 10 {
		s += fmt.Sprintf(" y %d más", n-10)
	}
	return s
}

type hallazgos struct {
	archivos                    int64 // los de la confirmación que más tiene
	grandes, secretos, generado rutasVistas
	nombres                     nombresDelRepo
	enlaces                     []enlaceQueSale
}

// esGenerado: jig no deja entrar lo que se regenera.
func esGenerado(ruta string) bool {
	partes := strings.Split(ruta, "/")
	return slices.ContainsFunc(partes[:len(partes)-1], carpetaRegenerada)
}

func carpetaRegenerada(nombre string) bool {
	return nombre == "node_modules" || nombre == "target" || nombre == ".venv"
}

// carpetaQueSeSalta es la que no se recorre al mirar una carpeta: la de git, la de jig y las que se regeneran.
func carpetaQueSeSalta(nombre string) bool {
	return nombre == ".git" || nombre == ".jig" || carpetaRegenerada(nombre)
}

// nombreBloqueado dice si es de los que jig no deja entrar por llevar claves. jh mira antes de que haya proyecto al que
// preguntar su regla: vale la lista entera, y solo por el nombre.
func nombreBloqueado(ruta string) bool { return reglaclaves.Full().Blocks(path.Base(ruta)) }

// recorrerHistoria mira lo que cambia cada confirmación respecto de su primer padre, que es lo que entra en jig. Los tamaños
// los dice un «git cat-file» al que se le pasan los contenidos según salen. Con base, los nombres parten de los que ya tenía.
func recorrerHistoria(ctx context.Context, r repoLocal, t topesSubida, rango, base string) (hallazgos, error) {
	var h hallazgos
	if base != "" {
		previos, err := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "ls-tree", "-r", "-z", "--name-only", "--full-tree", base)...).Output()
		if err != nil {
			return h, err
		}
		for ruta := range strings.SplitSeq(string(previos), "\x00") {
			if ruta != "" {
				h.nombres.pon(ruta, "")
			}
		}
		h.nombres.choques, h.nombres.malas = nil, rutasVistas{} // lo que jig ya tiene no se vuelve a mirar
	}
	log := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "log", "-z", "--first-parent", "--diff-merges=first-parent",
		"--reverse", "--root", "--raw", "--no-abbrev", "--no-renames", "--no-relative", "--no-show-signature", "--format=%x01%H", rango, "--")...)
	medir := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "cat-file", "--batch-check=%(objectsize) %(rest)")...)
	cambios, err := log.StdoutPipe()
	if err != nil {
		return h, err
	}
	pedidos, err := medir.StdinPipe()
	if err != nil {
		return h, err
	}
	medidas, err := medir.StdoutPipe()
	if err != nil {
		return h, err
	}
	if err := medir.Start(); err != nil {
		return h, err
	}
	if err := log.Start(); err != nil {
		_ = pedidos.Close()
		_ = medir.Wait()
		return h, err
	}
	hecho := make(chan rutasVistas)
	go func() {
		var grandes rutasVistas
		sc := bufio.NewScanner(medidas)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			n, ruta, _ := strings.Cut(sc.Text(), " ")
			if peso, err := strconv.ParseInt(n, 10, 64); err == nil && peso > t.Archivo {
				grandes.anota(ruta)
			}
		}
		_, _ = io.Copy(io.Discard, medidas)
		hecho <- grandes
	}()
	esArchivo := func(modo string) int64 {
		if modo == "000000" || modo == "160000" { // no está, o es un submódulo
			return 0
		}
		return 1
	}
	w := bufio.NewWriter(pedidos)
	var hay int64
	var confirmacion string
	var puestas, quitadas []string
	var enlaces [][2]string // blob y ruta de cada enlace simbólico que ha habido
	vistos := map[[2]string]bool{}
	// cerrar aplica los nombres de una confirmación: primero se quitan, que un nombre puede cambiar de forma en ella.
	cerrar := func() {
		for _, ruta := range quitadas {
			h.nombres.quita(ruta)
		}
		for _, ruta := range puestas {
			h.nombres.pon(ruta, confirmacion)
		}
		puestas, quitadas = puestas[:0], quitadas[:0]
		h.archivos = max(h.archivos, hay)
	}
	sc := porNulos(cambios)
	var meta []string
	for sc.Scan() {
		l := sc.Text()
		if meta == nil {
			if sha, ok := strings.CutPrefix(l, "\x01"); ok { // empieza otra confirmación: la anterior está entera
				cerrar()
				confirmacion = sha
			} else if f := strings.Fields(l); len(f) == 5 && strings.HasPrefix(f[0], ":") {
				meta = f
			}
			continue
		}
		f, ruta := meta, l
		meta = nil
		if !t.DejaFuera || !esGenerado(ruta) { // lo que se queda fuera no cuenta
			hay += esArchivo(f[1]) - esArchivo(f[0][1:])
		}
		if esArchivo(f[1]) == 0 {
			quitadas = append(quitadas, ruta)
			continue
		}
		puestas = append(puestas, ruta)
		if esGenerado(ruta) {
			h.generado.anota(ruta)
		}
		if nombreBloqueado(ruta) {
			h.secretos.anota(ruta)
		}
		if e := [2]string{f[3], ruta}; f[1] == "120000" && !vistos[e] && len(enlaces) < maxVistas && !(t.DejaFuera && esGenerado(ruta)) {
			vistos[e], enlaces = true, append(enlaces, e)
		}
		if t.Archivo > 0 {
			fmt.Fprintf(w, "%s %s\n", f[3], strings.ReplaceAll(ruta, "\n", " "))
		}
	}
	cerrar()
	errLeer := sc.Err()
	_, _ = io.Copy(io.Discard, cambios)
	errEscribir := errors.Join(w.Flush(), pedidos.Close())
	h.grandes = <-hecho
	if err := errors.Join(errLeer, errEscribir, log.Wait(), medir.Wait()); err != nil {
		return h, err
	}
	h.enlaces, err = enlacesQueSalen(ctx, r, enlaces)
	return h, err
}

type contador int64

func (c *contador) Write(b []byte) (int, error) {
	*c += contador(len(b))
	return len(b), nil
}

// pesoDelBulto es lo que pesa lo que «jig git upload» va a mandar: el mismo «git bundle», contado y no guardado.
func pesoDelBulto(ctx context.Context, r repoLocal) (int64, error) {
	var n contador
	cmd := exec.CommandContext(ctx, "git", argumentosGit(r.raiz, "-c", "pack.threads=1", "bundle", "create", "-q", "-", r.ref)...)
	cmd.Stdout = &n
	err := cmd.Run()
	return int64(n), err
}

// revisarTopes devuelve lo que impide subir y lo que conviene saber, cada cosa con lo que se puede hacer. Con base, mira solo
// lo que hay después de ella: lo demás ya está en jig.
func revisarTopes(ctx context.Context, r repoLocal, t topesSubida, base string) (impide, avisos []string, err error) {
	rango, bulto := r.sha, r
	if base != "" {
		rango, bulto.ref = base+".."+r.sha, base+".."+r.ref
	}
	ilegible := fallo(salidaOtro, "No se pudo leer la historia del repositorio (hace falta git 2.31 o posterior).")
	if t.Confirmaciones > 0 {
		s, err := salidaGit(ctx, r.raiz, "rev-list", "--count", "--first-parent", rango, "--")
		n, errN := strconv.ParseInt(s, 10, 64)
		if err != nil || errN != nil {
			return nil, nil, ilegible
		}
		if n > t.Confirmaciones {
			impide = append(impide, fmt.Sprintf("La historia tiene %d confirmaciones y entran %d. Sube una rama sin historia: «git checkout --orphan limpia && git commit -m inicio» y repite con --rama limpia.", n, t.Confirmaciones))
		}
	}
	if t.Subida > 0 {
		n, err := pesoDelBulto(ctx, bulto)
		if err != nil {
			return nil, nil, ilegible
		}
		if n > t.Subida {
			x := citar(r.raiz)
			impide = append(impide, fmt.Sprintf("Lo que va sobre los cambios hechos en jighub se manda en un solo paquete: pesa %d MiB y entran %d MiB. Súbelo por partes: «git -C %s branch parte <una confirmación de en medio>», «jh subir %s --rama parte» y después «jh subir %s --rama %s». Si una sola confirmación ya pesa eso, saca de ella lo que sobre.",
				(n+1<<20-1)>>20, t.Subida>>20, x, x, x, citar(r.rama)))
		}
	}
	h, err := recorrerHistoria(ctx, r, t, rango, base)
	if err == nil && base != "" { // en un tramo la cuenta no empieza de cero: vale la del árbol de la punta
		var a arbolPunta
		a, err = mirarArbol(ctx, r)
		h.archivos = a.archivos
	}
	if err != nil {
		return nil, nil, ilegible
	}
	if t.Archivos > 0 && h.archivos > t.Archivos {
		impide = append(impide, fmt.Sprintf("Alguna confirmación llega a %d archivos y un proyecto admite %d. Quita de la historia lo que sobre (git filter-repo --invert-paths --path CARPETA) o repártelo en varios proyectos.", h.archivos, t.Archivos))
	}
	queda := func(texto string) {
		if t.DejaFuera {
			avisos = append(avisos, "Se quedarán fuera. "+texto)
		} else {
			impide = append(impide, texto)
		}
	}
	if len(h.grandes.orden) > 0 {
		queda(fmt.Sprintf("Archivos de más de %d MiB en la historia: %s. Para quitarlos: git filter-repo --strip-blobs-bigger-than %dM", t.Archivo>>20, h.grandes.texto(), t.Archivo>>20))
	}
	if len(h.generado.orden) > 0 {
		queda("Carpetas que se regeneran (node_modules, target, .venv) en la historia: " + h.generado.texto() + ". Para quitarlas: git filter-repo --invert-paths --path CARPETA")
	}
	if len(h.secretos.orden) > 0 { // no impiden nada; si entran o no lo deciden el jig de aquí y el [scan] del proyecto
		avisos = append(avisos, "Archivos de claves en la historia: "+h.secretos.texto()+". "+puedenEntrar+" Si alguna clave estuvo en git, cámbiala.")
	}
	if len(h.enlaces) > 0 {
		avisos = append(avisos, avisoDeEnlaces(r, h.enlaces))
	}
	return append(impide, h.nombres.problemas(ctx, r, t.DejaFuera)...), avisos, nil
}

// ajustarTopes deja los topes que jig aplica a esta subida. A un proyecto vacío deja fuera lo que no entra y no mira las
// confirmaciones; sobre uno con historia, todo lo que no entra la rechaza. El tope del total (Subida) es el del paquete de
// git: en un proyecto vacío, y sobre lo que ya salió de este repositorio, jig manda la historia contenido a contenido y no
// lo mira; empaqueta solo lo que va sobre cambios hechos en jighub.
func (p *peticion) ajustarTopes(t topesSubida, vacio bool, remoto, proyecto string, s situacionGit) (topesSubida, error) {
	if vacio {
		if t.DejaFuera {
			t.Confirmaciones = 0
		}
		t.Subida = 0
		return t, nil
	}
	t.DejaFuera = false
	if t.Subida > 0 {
		origen, err := p.origenDePunta(remoto, proyecto)
		if err != nil {
			return t, err
		}
		if s.linea[origen] {
			t.Subida = 0
		}
	}
	return t, nil
}

var errSinJig = errors.New("falta jig")

// puedenEntrar es lo que se dice de los archivos de claves antes de subir: jh no sabe cuáles frenará el destino.
const puedenEntrar = "Pueden entrar en el proyecto: solo se quedan fuera los que frenen sus reglas [scan] (o todos, con un jig anterior a la 309), y jig los nombra al subir."

// ordenesPorRed son las órdenes de jig que jh corre contra el servidor, con las operaciones POST /v1/<op> que manda cada una.
// El proxy publicado solo deja pasar las de JIGD_OPS (deploy/linux): una orden que no esté aquí no se corre, y la prueba
// TestLoQueJhPideAJigPasaElProxy mira que cada operación esté en esa lista. «jig projects» no está: enseña los proyectos.
var ordenesPorRed = map[string][]string{
	"log":        {"log"},
	"git export": {"git_bundle"},
	"clone":      {"trunk_tree", "trunk_records", "trunk_blobs"}, // «bajar» (bajar_jig.go)
	"sync":       {"trunk_tree", "trunk_records", "trunk_blobs"},
	"git upload": {"ping", "git_mirror", "history_base", "history_missing", "history_put", "history_pack", "history_apply", "git_bundle_put", "git_bundle_apply"},
	"push":       {"ping", "push_state", "history_missing", "history_put", "history_pack", "push_apply"},
}

// ordenPorRed es qué orden de jig son esos argumentos, sin --server ni --project.
func ordenPorRed(args []string) string {
	var v []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--server" || args[i] == "--project" {
			i++
			continue
		}
		v = append(v, args[i])
	}
	switch {
	case len(v) == 0:
		return ""
	case v[0] == "git" && len(v) > 1:
		return v[0] + " " + v[1]
	}
	return v[0]
}

// jigNeutro corre jig fuera de toda carpeta suya (dentro de una, --server no vale) y devuelve el resultado de --json.
func (p *peticion) jigNeutro(args ...string) (json.RawMessage, error) {
	if orden := ordenPorRed(args); ordenesPorRed[orden] == nil {
		return nil, errors.New("jh no corre «jig " + orden + "» por la red: el proxy no la deja pasar")
	}
	return p.jigEn(os.TempDir(), args...)
}

// errorDeJig es un «no» de jig con su código y su motivo, para decirlo en claro.
type errorDeJig struct {
	msg, codigo, motivo, ruta string
	causa                     string          // de un «access»: la sesión no vale o no llega a eso
	punta                     []rutaDeLaPunta // de un «tip_blocked»; nil si jig no la da
}

func (e *errorDeJig) Error() string { return e.msg }

// jigEn corre jig en dir y devuelve el resultado de --json.
func (p *peticion) jigEn(dir string, args ...string) (json.RawMessage, error) {
	salida, errJig := p.correrJig()(p.ctx, dir, append(args, "--json")...)
	if errors.Is(errJig, exec.ErrNotFound) || errors.Is(errJig, fs.ErrNotExist) {
		return nil, errSinJig
	}
	// jig 307: «jig push --json» sin nada que subir contesta en texto.
	if errJig == nil && slices.Contains(args, "push") && !json.Valid(salida) && bytes.Contains(salida, []byte("ya está al día")) {
		return json.RawMessage(`{"up_to_date":true}`), nil
	}
	var r struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  struct {
			Code    string          `json:"code"`
			Message string          `json:"message"`
			Details json.RawMessage `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(salida, &r) == nil && r.OK {
		return r.Result, nil
	}
	var ensayo struct {
		TipBlocked bool            `json:"tip_blocked"`
		Punta      []rutaDeLaPunta `json:"tip_review"`
	}
	if r.Error.Message == "" && json.Unmarshal(r.Result, &ensayo) == nil && ensayo.TipBlocked { // no trae mensaje: solo el informe
		return nil, &errorDeJig{msg: p.tr("la punta tiene algo que no puede salir (tip_blocked)"), codigo: jigPuntaTapada, motivo: jigPuntaTapada, punta: ensayo.Punta}
	}
	msg := r.Error.Message
	var sale *exec.ExitError
	if msg == "" && errors.As(errJig, &sale) { // sin sesión, jig lo dice por los errores aunque se pida --json
		msg = taparJig(string(sale.Stderr))
	}
	if msg == "" {
		msg = "no contestó nada que se entienda"
		if errJig != nil {
			msg = errJig.Error()
		}
	}
	var detalles struct {
		Reason string `json:"reason"`
		Path   string `json:"path"`
		Cause  string `json:"cause"`
	}
	_ = json.Unmarshal(r.Error.Details, &detalles) // sin detalles no hay motivo
	if detalles.Reason == "" {
		detalles.Reason = motivo313(msg)
	}
	return nil, &errorDeJig{msg: linea(msg), codigo: r.Error.Code, motivo: detalles.Reason, ruta: detalles.Path, causa: detalles.Cause}
}

// renglonDeSubidas es el formato del recuento, entero para que se traduzca y concuerde. proyectoVacio: es la primera subida.
func renglonDeSubidas(n uint64, proyectoVacio bool) string {
	switch {
	case proyectoVacio && n == 1:
		return "%d confirmación; el tronco llega a @%d."
	case proyectoVacio:
		return "%d confirmaciones; el tronco llega a @%d."
	case n == 1:
		return "%d confirmación nueva; el tronco llega a @%d."
	}
	return "%d confirmaciones nuevas; el tronco llega a @%d."
}

// esModoConCeros es el «no» de jig a una carpeta guardada como «040000»: git lo admite (solo avisa, zeroPaddedFilemode) y
// lo llevan historias viejas.
func esModoConCeros(msg string) bool {
	return strings.Contains(msg, "modo Git 040000") || strings.Contains(msg, "Git mode 040000")
}

// recetaSinCeros reescribe las carpetas en una copia aparte: «fast-import» las guarda bien. La copia del usuario no se toca.
func recetaSinCeros(r repoLocal, destino proyectoSubido) string {
	x, copia := citar(r.raiz), citar(strings.TrimSuffix(r.raiz, ".git")+"-arreglado.git")
	return "Tu historia tiene carpetas escritas en un formato antiguo que git admite y jig todavía no («git fsck» las llama zeroPaddedFilemode). " +
		"Haz una copia arreglada, sin tocar la tuya, y súbela:\n  git init --bare -b " + citar(r.rama) + " " + copia +
		"\n  git -C " + x + " fast-export --all --signed-tags=strip --tag-of-filtered-object=rewrite | git -C " + copia + " fast-import" +
		"\n  jh subir " + copia + " --rama " + citar(r.rama) + " --dueno " + citar(destino.Org) + " --nombre " + citar(destino.Slug) +
		"\nEn la copia cambian los identificadores de las confirmaciones desde la primera afectada: sigue trabajando en jighub o desde la copia."
}

// recetaDeEnlaceEnIngles traduce lo fijo de enlaceEnLaHistoria, que va detrás de lo que contesta jig.
var recetaDeEnlaceEnIngles = strings.NewReplacer(
	"Está en la historia: borrarlo en una confirmación nueva no basta.", "It is in the history: deleting it in a new commit isn’t enough.",
	"Quita de toda la historia todos los que salen del proyecto (jig para en el primero)", "Remove from the whole history all that lead outside the project (jig stops at the first)",
	"Quítalo de toda la historia", "Remove it from the whole history",
	" y repite la orden:", " and repeat the command:",
	"(filter-repo no viene con git, se instala aparte; reescribe la historia de esa carpeta: si la compartes, hazlo en una copia recién clonada).",
	"(filter-repo doesn’t come with git, install it separately; it rewrites that folder’s history: if you share it, do it on a fresh clone).")

// enlaceEnLaHistoria dice cómo quitar un enlace que jig no admite y está en una confirmación. Si ya se conocen todos los que
// salen (avisoDeEnlaces), va esa orden: jig para en el primero y de uno en uno habría que repetir.
func enlaceEnLaHistoria(raiz, ruta string, avisos []string) string {
	orden, que := "git -C "+citar(raiz)+" filter-repo --force --invert-paths --path "+citar(ruta), "Quítalo de toda la historia"
	for _, a := range avisos {
		if _, todos, hay := strings.Cut(a, "repite: "); hay && strings.HasPrefix(a, cabezaDeEnlaces) {
			orden, que = todos, "Quita de toda la historia todos los que salen del proyecto (jig para en el primero)"
			if !strings.Contains(orden+" ", "--path "+citarExacto(ruta)+" ") {
				orden += " --path " + citarExacto(ruta)
			}
		}
	}
	return "\nEstá en la historia: borrarlo en una confirmación nueva no basta. " + que + " y repite la orden:\n  " + orden +
		"\n(filter-repo no viene con git, se instala aparte; reescribe la historia de esa carpeta: si la compartes, hazlo en una copia recién clonada)."
}

// archivoFuera es un archivo de la historia que jig no dejó entrar. Commit falta cuando la subida creó el proyecto. Exposed: es
// una clave que git ya tuvo, así que quitarla del envío no basta. jig nunca manda el contenido.
type archivoFuera struct {
	Path    string `json:"path"`
	Why     string `json:"why"`
	Commit  string `json:"commit"`
	Size    int64  `json:"size"`
	Exposed bool   `json:"exposed_in_git"`
}

// anotarFuera manda al servidor lo que la subida dejó fuera, para que también se vea en la pantalla de la migración. Lo
// guarda solo de quien puede pedirla: a los demás, y a un servidor sin esa ruta, se les queda en lo que se escribe aquí, así
// que un rechazo no es un fallo de la subida.
func (p *peticion) anotarFuera(destino proyectoSubido, resultado []byte) {
	var subido struct {
		ExcludedCount int            `json:"excluded_count"`
		Excluded      []archivoFuera `json:"excluded"`
	}
	if json.Unmarshal(resultado, &subido) != nil || subido.ExcludedCount <= 0 {
		return
	}
	corto := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n])
		}
		return s
	}
	type fuera struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	}
	lista := []fuera{}
	for _, x := range subido.Excluded[:min(len(subido.Excluded), 1000)] {
		lista = append(lista, fuera{corto(x.Path, 500), corto(x.Why, 200)})
	}
	_, _ = p.api(http.MethodPost, "/api/v1/projects/"+url.PathEscape(destino.Org)+"/"+url.PathEscape(destino.Slug)+"/upload-excluded", nil,
		map[string]any{"excluded_count": subido.ExcludedCount, "excluded": lista})
}

// lineasFuera es la lista tal como la da jig, entera (el servidor nombra hasta 1000), y el aviso de cada clave que cambiar.
func lineasFuera(total int, fuera []archivoFuera) []string {
	if total <= 0 {
		return nil
	}
	corto := func(c string) string { return linea(c[:min(len(c), 12)]) }
	out := []string{fmt.Sprintf("Quedaron fuera %d archivos:", total)}
	for _, x := range fuera {
		var datos []string
		if x.Size > 0 {
			datos = append(datos, fmt.Sprintf("%d bytes", x.Size))
		}
		if x.Commit != "" {
			datos = append(datos, "confirmación "+corto(x.Commit))
		}
		l := "  " + linea(x.Path) + ": " + linea(x.Why)
		if len(datos) > 0 {
			l += " (" + strings.Join(datos, ", ") + ")"
		}
		out = append(out, l)
	}
	if resto := total - len(fuera); resto > 0 {
		out = append(out, fmt.Sprintf("  y %d más que el servidor no nombra.", resto))
	}
	for _, x := range fuera {
		if !x.Exposed {
			continue
		}
		l := "AVISO: esa clave ya estuvo en git, cámbiala: " + linea(x.Path)
		if x.Commit != "" {
			l += " (primera confirmación " + corto(x.Commit) + ")"
		}
		out = append(out, l)
	}
	return out
}

type proyectoSubido struct {
	Org        string `json:"org"`
	Slug       string `json:"slug"`
	JigProject string `json:"jig_project"`
	Visibility string `json:"visibility"`
	URL        string `json:"url"`
	// ReceiveOnly: enlazado (`jig push`). Solo lo trae el detalle del proyecto.
	ReceiveOnly bool `json:"receive_only,omitempty"`
}

const ilegibleRespuesta = "El servidor contestó algo que no se entiende."

// ordenDeClonar es la orden que trae el proyecto. Va el nombre que tiene en jig y no la dirección de su página: con ella, jig no
// renueva su sesión ante un proyecto recién creado y contesta «no existe».
func ordenDeClonar(remoto, nombreJig string) string {
	return "jig clone " + citar(remoto+"/"+nombreJig)
}

// dondeRecibe es a qué servidor de jig se sube, con sus topes.
func (p *peticion) dondeRecibe() (topesSubida, error) {
	var t topesSubida
	datos, err := p.api(http.MethodGet, "/api/v1/user/upload", nil, nil)
	if err != nil {
		return t, err
	}
	if json.Unmarshal(datos, &t) != nil {
		return t, fallo(salidaServidor, ilegibleRespuesta)
	}
	if !reRemotoJig.MatchString(t.Remoto) {
		return t, fallo(salidaRechazo, "Esta instalación no recibe repositorios por red: eso lo abre quien la administra. "+
			"Mientras, crea el proyecto con «"+terminalid.Nombre+" proyecto crear <organización/nombre>» y sube los archivos con «"+terminalid.Nombre+" escribir».")
	}
	return t, nil
}

// sinEspacioPersonal es lo que se dice a quien no tiene dónde a su nombre: un agente, o una persona en una instalación
// propia. Nombra las organizaciones de la cuenta; sin «org.read» no se pueden listar y dice dónde verlas.
func (p *peticion) sinEspacioPersonal(donde string) error {
	msg := "No tienes espacio personal aquí: di " + donde + " con --dueno <organización>."
	var mias pagina[struct {
		Slug string `json:"slug"`
	}]
	if datos, err := p.api(http.MethodGet, "/api/v1/orgs", nil, nil); err == nil && json.Unmarshal(datos, &mias) == nil && len(mias.Data) > 0 {
		var nombres []string
		for _, o := range mias.Data {
			nombres = append(nombres, linea(o.Slug))
		}
		return uso(msg + " Estás en: " + strings.Join(nombres, ", ") + ".")
	}
	return uso(msg + " Su nombre sale en la web, al crear un proyecto («Dueño», en /nuevo).")
}

// destinoDe es el proyecto de esta copia: el que se diga, el de la última vez o tu espacio y el nombre del repositorio.
func (p *peticion) destinoDe(r repoLocal, t topesSubida) (org, nombre string, rec recuerdo, err error) {
	rec = leerRecuerdos(r)[t.Remoto]
	org, nombre = p.valores["dueno"], p.valores["nombre"]
	if (org == "" || org == rec.Org) && (nombre == "" || nombre == rec.Nombre) && rec.Org != "" {
		org, nombre = rec.Org, rec.Nombre
	} else {
		rec = recuerdo{}
	}
	if org == "" {
		org = t.Personal
	}
	if org == "" {
		return "", "", rec, p.sinEspacioPersonal(p.tr("dónde"))
	}
	if nombre == "" {
		nombre = nombreDeRepo(r)
	}
	if !reProyecto.MatchString(org + "/" + nombre) {
		return "", "", rec, uso("«" + linea(org+"/"+nombre) + "» no sirve de organización/nombre: usa --nombre (letras sin acentos, números, punto, guion) o --dueno.")
	}
	return org, nombre, rec, nil
}

// proyectoSonda es por el que se pregunta a jig si tiene sesión cuando aún no hay proyecto: la lista no se publica por el
// proxy y leer la punta de uno sí. Que no exista, o que la sesión no llegue a él, ya dice que la sesión vale.
const proyectoSonda = "jh-sesion"

// jigAlcanza pregunta a jig por la punta de ese proyecto. false sin error: hay sesión y el proyecto no está a su alcance.
func (p *peticion) jigAlcanza(remoto, proyecto string) (bool, error) {
	_, err := p.jigNeutro("--server", remoto, "--project", proyecto, "log", "-n", "1")
	switch {
	case err == nil:
		return true, nil
	case sinProyecto(err):
		return false, nil
	}
	return false, err
}

// entraJig mira que jig esté y tenga sesión en ese servidor, antes de crear o traer nada.
func (p *peticion) entraJig(t topesSubida) error {
	entra := "jig login " + t.Remoto
	if _, err := p.jigAlcanza(t.Remoto, proyectoSonda); errors.Is(err, errSinJig) {
		s, errS := p.sesionVigente("")
		if errS != nil {
			return errS
		}
		return fallo(salidaOtro, "Falta jig. Instálalo, ponlo en tu PATH y entra:\n  curl -fsSL "+s.Servidor+"/install.sh | sh\n  export PATH=\"$HOME/.jig/bin:$PATH\"\n  "+entra+"   (al aprobar, «Todos en los que tengas un rol»)\n(si tu jighub no sirve el instalador, jig está en https://github.com/jighub-dev/jig)")
	} else if err != nil && p.sinCrear {
		return fallo(salidaSesion, "jig no pudo hablar con "+t.Remoto+": "+err.Error())
	} else if err != nil {
		msg := "jig no pudo hablar con " + t.Remoto + ": " + err.Error()
		if !strings.Contains(err.Error(), entra) { // jig ya suele decir cómo se entra: una vez basta
			msg += p.tr("\nSi no has entrado con jig:\n  ") + entra
		}
		return fallo(salidaSesion, msg)
	}
	return nil
}

// buscarProyecto es el proyecto si ya existe; nil si no.
func (p *peticion) buscarProyecto(org, nombre string) (*proyectoSubido, error) {
	datos, err := p.api(http.MethodGet, "/api/v1/projects/"+url.PathEscape(org)+"/"+url.PathEscape(nombre), nil, nil)
	var f *falla
	if errors.As(err, &f) && f.salida == salidaNoExiste {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ya proyectoSubido
	if json.Unmarshal(datos, &ya) != nil {
		return nil, fallo(salidaServidor, ilegibleRespuesta)
	}
	return &ya, nil
}

func (p *peticion) proyectoVacio(x proyectoSubido) (bool, error) {
	datos, err := p.api(http.MethodGet, "/api/v1/projects/"+url.PathEscape(x.Org)+"/"+url.PathEscape(x.Slug)+"/tree", nil, nil)
	if err != nil {
		return false, err
	}
	var arbol struct {
		Tx      uint64            `json:"tx"`
		Entries []json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(datos, &arbol) != nil {
		return false, fallo(salidaServidor, ilegibleRespuesta)
	}
	return arbol.Tx <= 1 && len(arbol.Entries) == 0, nil
}

// mirarDestino es el proyecto que ya está, si está, y si está vacío.
func (p *peticion) mirarDestino(ya *proyectoSubido, visibilidad string, pedida bool) (destino proyectoSubido, vacio bool, err error) {
	if ya == nil {
		return destino, true, nil
	}
	destino = *ya
	if !reProyectoJig.MatchString(destino.JigProject) {
		return destino, false, fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
	}
	if vacio, err = p.proyectoVacio(destino); err != nil {
		return destino, false, err
	}
	// La primera subida no puede acabar en un sitio más visible del que se pidió; las siguientes van donde ya está.
	if (vacio || pedida) && destino.Visibility != visibilidad {
		return destino, false, fallo(salidaChoque, fmt.Sprintf("%s/%s ya existe y es %s, no %s. Si quieres subir ahí, repite con --visibilidad %s.",
			linea(destino.Org), linea(destino.Slug), linea(destino.Visibility), visibilidad, linea(destino.Visibility)))
	}
	return destino, vacio, nil
}

// comoPoderCrear completa el «no» de crear a quien le falta marcarlo: la sesión de «jh» no lo lleva de fábrica, y en la
// pantalla de aprobar son dos casillas que no se adivinan.
func (p *peticion) comoPoderCrear(err error) error {
	var f *falla
	if !errors.As(err, &f) || f.estado != http.StatusForbidden || !bytes.Contains(f.json, []byte(`"token_permission"`)) {
		return err
	}
	s, errS := p.sesionVigente("")
	if errS != nil {
		return err
	}
	f.msg += p.tr("\nEntra otra vez y, al aprobar, marca «Todos los que puedes ver» y «Crear proyectos nuevos vacíos»:\n  ") +
		terminalid.Nombre + " entrar " + s.Servidor + p.tr("\no crea el proyecto vacío en la web y repite con --dueno y --nombre.")
	return f
}

func (p *peticion) crearProyecto(org, nombre, visibilidad string) (proyectoSubido, error) {
	var nuevo struct {
		Project       proyectoSubido `json:"project"`
		UploadCommand string         `json:"upload_command"`
		UploadNote    string         `json:"upload_note"`
	}
	datos, err := p.api(http.MethodPost, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/empty", nil, map[string]any{"slug": nombre, "visibility": visibilidad})
	if err != nil {
		return nuevo.Project, err
	}
	if json.Unmarshal(datos, &nuevo) != nil {
		return nuevo.Project, fallo(salidaServidor, ilegibleRespuesta)
	}
	if nuevo.UploadCommand == "" {
		return nuevo.Project, fallo(salidaRechazo, "El proyecto se creó, vacío, pero no se le puede subir: "+linea(nuevo.UploadNote))
	}
	return nuevo.Project, nil
}

func (p *peticion) subirRepo() error {
	visibilidad, pedida := p.valores["visibilidad"], p.valores["visibilidad"] != ""
	switch visibilidad {
	case "":
		visibilidad = "private"
	case "private", "internal", "public":
	default:
		return uso("--visibilidad es private, internal o public.")
	}
	if hay := p.mirarCarpeta(p.args[0]); hay.clase != hayGit {
		return p.subirConJig(hay, visibilidad, pedida)
	}
	if p.valores["confirmar"] != "" {
		return uso("--confirmar es para un proyecto de jig: un repositorio de git no lo lleva.")
	}
	if p.marcas["ci"] { // antes de arrancar git o jig: el token sale del entorno (subir_ci.go)
		recoger, err := p.prepararCI()
		if err != nil {
			return err
		}
		defer recoger()
	}
	repo, err := abrirRepo(p.ctx, p.args[0], p.valores["rama"], p.banderasDeDestino())
	if err != nil {
		return err
	}
	if v := p.valores["dueno"]; v != "" {
		repo.dueno = " --dueno " + citar(v)
	}
	// Antes de mirar nada más: «--estado» tampoco puede decir que mandaría lo que luego no entra.
	if repo.superficial {
		x := citar(repo.raiz)
		return fallo(salidaRechazo, "Es un clon superficial, le falta historia: no se creó ni se subió nada. Tráela entera y repite:\n  git -C "+x+
			" fetch --unshallow\n  jh subir "+x+repo.repetir)
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	org, nombre, rec, err := p.destinoDe(repo, t)
	if err != nil {
		return err
	}
	entra := "jig login " + t.Remoto
	if err := p.entraJig(t); err != nil {
		return err
	}

	ya, err := p.buscarProyecto(org, nombre)
	if err != nil {
		return err
	}
	destino, vacio, err := p.mirarDestino(ya, visibilidad, pedida)
	if err != nil {
		return err
	}
	if destino.ReceiveOnly && !p.marcas["estado"] {
		return fallo(salidaRechazo, "No se subió nada: "+linea(destino.Org+"/"+destino.Slug)+" solo recibe. "+authz.ReceiveOnlyPhrase)
	}
	arbol, err := mirarArbol(p.ctx, repo)
	if err != nil {
		return fallo(salidaOtro, "No se pudo leer el repositorio.")
	}
	delRepo := avisosDelRepo(p.ctx, repo, arbol, t.Archivo)
	s := situacionGit{Estado: estadoSinSubir}
	if !vacio {
		if s, err = p.situacion(repo, t.Remoto, destino.JigProject); err != nil {
			return err
		}
	}
	// Lo que impide subir lo dice igual «--estado» que la subida: un ensayo que calla no sirve.
	revisar := func() (impide, avisos []string, err error) {
		tt, err := p.ajustarTopes(t, vacio, t.Remoto, destino.JigProject, s)
		if err != nil {
			return nil, nil, err
		}
		impide, avisos, err = revisarTopes(p.ctx, repo, tt, s.Base)
		return impide, append(avisos, delRepo...), err
	}
	if p.marcas["estado"] {
		if !vacio && s.Estado != estadoPorSubir && s.Estado != estadoSinSubir {
			return p.diEstado(repo, ya, s, delRepo, nil)
		}
		impide, avisos, err := revisar()
		if err != nil {
			return err
		}
		return p.diEstado(repo, ya, s, avisos, impide)
	}
	// Sin decir cuál, solo se sube la rama de la última vez (o la principal): otra acabaría en el tronco sin querer. Si no
	// hay ni una ni otra y el repositorio tiene varias, se pregunta.
	esperada, porQue := repo.principal, p.tr("la principal es")
	if rec.Rama != "" && !vacio {
		esperada, porQue = rec.Rama, p.tr("lo que subiste salió de")
	}
	if p.valores["rama"] == "" && esperada != "" && repo.rama != esperada {
		x := citar(repo.raiz)
		return fallo(salidaChoque, fmt.Sprintf("Estás en la rama %s y %s %s: di cuál subir al tronco.\n  jh subir %s --rama %s%s\n  jh subir %s --rama %s%s",
			linea(repo.rama), porQue, linea(esperada), x, citar(esperada), repo.repetir, x, citar(repo.rama), repo.repetir))
	}
	if p.valores["rama"] == "" && esperada == "" && len(repo.ramas) > 1 {
		return fallo(salidaChoque, fmt.Sprintf("No se sabe cuál es la rama principal (las que hay: %s): di cuál subir al tronco.\n  jh subir %s --rama %s%s",
			linea(algunas(repo.ramas, 10)), citar(repo.raiz), citar(repo.rama), repo.repetir))
	}
	if !vacio {
		switch s.Estado {
		case estadoSinRelacion, estadoDivergido:
			return p.choqueDeSubida(repo, destino, s)
		case estadoAlDia, estadoJigAvanzo:
			if p.soloRevisar {
				return p.diEstado(repo, ya, s, delRepo, nil)
			}
			recordar(repo, t.Remoto, recuerdo{Org: org, Nombre: nombre, Rama: repo.rama})
			// Lo que se quedó sin poner (una subida cortada, una etiqueta nueva) entra al repetir.
			cuenta := p.ponerEtiquetas(repo, t.Remoto, destino).lineas(linea(destino.Org + "/" + destino.Slug))
			if p.json() {
				return p.diEstado(repo, ya, s, append(delRepo, cuenta...), nil)
			}
			if err := p.diEstado(repo, ya, s, delRepo, nil); err != nil {
				return err
			}
			for _, l := range cuenta {
				p.di("%s", p.enIdioma(l))
			}
			return nil
		}
	}

	impide, avisos, err := revisar()
	if err != nil {
		return err
	}
	if len(impide) > 0 {
		msg := "No cabe; no se creó ni se subió nada.\n- " + strings.Join(slices.Concat(impide, avisos), "\n- ")
		f := fallo(salidaRechazo, msg)
		f.json, _ = json.Marshal(map[string]any{"error": map[string]any{"code": "upload_limits", "message": msg,
			"details": map[string]any{"problems": impide, "warnings": avisos}}})
		return f
	}
	if p.soloRevisar { // «jh subir-varios» mirando: hasta aquí no se ha creado nada
		return p.diRevision(ya, s.Pendientes, avisos)
	}
	if !p.json() {
		for _, a := range avisos {
			p.di("Aviso: %s", limpiar(p.enIdioma(a)))
		}
	}
	creado := ya == nil
	if creado && p.sinCrear {
		return noSeCrea(org, nombre)
	}
	if creado {
		if destino, err = p.crearProyecto(org, nombre, visibilidad); err != nil {
			return p.comoPoderCrear(err)
		}
		if !reProyectoJig.MatchString(destino.JigProject) {
			return fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
		}
	}
	recordar(repo, t.Remoto, recuerdo{Org: org, Nombre: nombre})
	origen, deRama, juntas := repo.raiz, p.valores["rama"], 0
	if !vacio {
		directa, err := p.subidaDirecta(t.Remoto, destino.JigProject, s)
		if err != nil {
			return err
		}
		if !directa {
			var sha string
			if sha, juntas, err = traducir(p.ctx, repo, s); err == nil && sha != "" {
				_, err = gitCon(p.ctx, s.espejo, nil, "", "update-ref", "refs/heads/"+ramaDeSubida, sha)
			}
			if err != nil {
				return fallo(salidaOtro, "No se pudo preparar la subida: "+err.Error())
			}
			if sha == "" {
				s.Estado, s.mias = estadoAlDia, nil
				s.cuenta()
				return p.diEstado(repo, ya, s, avisos, nil)
			}
			origen, deRama = s.espejo, ramaDeSubida
		}
	}
	args := []string{"--server", t.Remoto, "git", "upload", origen, "--project", destino.JigProject}
	if deRama != "" {
		args = append(args, "--branch", deRama)
	}
	p.calla = arbol.yaDicho()
	resultado, err := p.jigConAvance(p.tr("subiendo la historia"), args...)
	p.calla = nil
	var no *errorDeJig
	if errors.As(err, &no) && no.motivo == "linked_receive_only" {
		return fallo(salidaRechazo, "No se subió: "+pushEnClaro[no.motivo])
	}
	if errors.As(err, &no) && no.motivo == "unsafe_symlink" && no.ruta != "" {
		receta := enlaceEnLaHistoria(repo.raiz, no.ruta, avisos)
		if p.ingles {
			receta = recetaDeEnlaceEnIngles.Replace(receta)
		}
		msg := "No se subió: " + no.msg + receta
		if creado {
			msg += "\n" + p.tr("El proyecto ") + linea(destino.Org+"/"+destino.Slug) + p.tr(" quedó creado y vacío: al repetir se sube ahí.")
		}
		return fallo(salidaRechazo, msg)
	}
	if errors.As(err, &no) && esModoConCeros(no.msg) {
		return fallo(salidaRechazo, "No se subió: "+no.msg+"\n"+recetaSinCeros(repo, destino))
	}
	if err != nil {
		return fallo(salidaRechazo, "No se subió: "+err.Error()+"\nEl proyecto "+linea(destino.Org+"/"+destino.Slug)+
			" existe y nada entra a medias; lo ya enviado se guarda 24 h. Corrige y repite la misma orden (--estado dice cómo quedó). Si jig dice que el token no tiene el alcance, antes (al aprobar, «Todos en los que tengas un rol»):\n  "+entra)
	}
	recordar(repo, t.Remoto, recuerdo{Org: org, Nombre: nombre, Rama: repo.rama})
	etiquetas := p.ponerEtiquetas(repo, t.Remoto, destino)
	p.anotarFuera(destino, resultado)
	if p.json() {
		crudo, err := json.Marshal(map[string]any{"project": destino, "created": creado, "pending": s.Pendientes, "upload": resultado, "warnings": avisos, "tags": etiquetas})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	var subido struct {
		Tx            uint64         `json:"tx"`
		Commits       uint64         `json:"commits"`
		ExcludedCount int            `json:"excluded_count"`
		Excluded      []archivoFuera `json:"excluded"`
	}
	if json.Unmarshal(resultado, &subido) != nil {
		return fallo(salidaOtro, "jig contestó algo que no se entiende: mira el proyecto antes de repetir.")
	}
	como := p.tr("ya existía")
	if creado {
		como = p.tr("creado ahora")
	}
	p.di("Subido %s/%s (%s, %s) %s", linea(destino.Org), linea(destino.Slug), p.enClaroVisibilidad(destino.Visibility), como, linea(destino.URL))
	p.di(renglonDeSubidas(subido.Commits, vacio), subido.Commits, subido.Tx)
	if juntas > 1 {
		p.di("Tus %d confirmaciones van en un solo cambio: se juntaron con lo de jighub y no encajan una a una.", juntas)
	}
	for _, l := range lineasFuera(subido.ExcludedCount, subido.Excluded) {
		p.di("%s", l)
	}
	for _, l := range etiquetas.lineas(linea(destino.Org + "/" + destino.Slug)) {
		p.di("%s", p.enIdioma(l))
	}
	if _, err := exec.LookPath("jig"); err != nil { // jh lo encuentra en ~/.jig/bin; al escribir «jig», la consola no
		p.di("Primero, para escribir «jig»: export PATH=\"$HOME/.jig/bin:$PATH\" (añádelo a ~/.zshrc o ~/.bashrc).")
	}
	p.di("Para trabajar en él: %s", ordenDeClonar(t.Remoto, destino.JigProject))
	p.di("y por cada tarea, tuya o de un agente: cd \"$(jig --server %s --project %s start \"describe la tarea\" | head -1)\"", t.Remoto, destino.JigProject)
	if creado {
		// Con git solo sube el código: quien viene de otro sitio se entera aquí de cómo traer lo demás.
		if remoto, err := salidaGit(p.ctx, repo.raiz, "config", "--get", "remote.origin.url"); err == nil {
			if traer := ordenDeIssues(remoto, linea(destino.Org)+"/"+linea(destino.Slug)); traer != "" {
				sitio := strings.TrimSuffix(destino.URL, "/"+destino.Org+"/"+destino.Slug)
				p.di("Sus issues, versiones y pull requests cerrados: %s", traer)
				p.di("Si es privado, en la web con un token: %s/migrar/%s?proyecto=%s/%s", linea(sitio), strings.Fields(traer)[3], linea(destino.Org), linea(destino.Slug))
			}
		}
		p.di("Tu equipo: «%s enlace crear %s/%s contributor» da un enlace de invitación para una persona. Un agente por MCP: «%s agente conectar».",
			terminalid.Nombre, linea(destino.Org), linea(destino.Slug), terminalid.Nombre)
		p.di("Qué le falta para quien llega: %s proyecto salud %s/%s", terminalid.Nombre, linea(destino.Org), linea(destino.Slug))
	}
	return nil
}
