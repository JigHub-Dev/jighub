package terminal

// `jh subir` cuando en la carpeta hay jig o no hay historia: va con «jig push», de jig a jig y sin git (con git se sigue por
// subir_repo.go). A una carpeta sin historia se la abre antes «jig init», en esta máquina. La primera vez no se crea ni se
// sube nada: se enseña el informe de «jig push --dry-run» y se repite con --confirmar. El proyecto que recibe queda enlazado
// a su origen y solo recibe.

import (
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
	"path/filepath"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

const (
	hayGit = iota // también lo que no es carpeta: abrirRepo dice por qué
	hayJig
	haySinHistoria
)

// loQueHay es lo que «jh subir» encuentra en la carpeta que le dan.
type loQueHay struct {
	clase    int
	raiz     string // dónde está lo encontrado; sin historia, la carpeta pedida
	proyecto string // el de jig
	hogar    string // el hogar de jig que lo guarda
	trabajo  bool   // es una carpeta de trabajo: jig deduce el proyecto desde dentro
	dentro   bool   // se pidió una subcarpeta de lo encontrado
}

func (p *peticion) hogarJig() string {
	if h := p.e.Var("JIG_HOME"); h != "" {
		return h
	}
	if casa := p.e.Var("HOME"); casa != "" {
		return filepath.Join(casa, ".jig")
	}
	return ""
}

// mirarCarpeta sube desde la carpeta hasta lo primero que haya; en el mismo sitio, jig gana a git. No llama a git. De jig es
// una carpeta de trabajo (.jig/folder.json) o una de la que jig sacó un proyecto (client-sources.json de su hogar, solo leído).
func (p *peticion) mirarCarpeta(carpeta string) loQueHay {
	abs, err := filepath.Abs(carpeta)
	if err != nil {
		return loQueHay{clase: hayGit}
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil { // «jig clone <url> <carpeta>» deja un enlace
		abs = real
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return loQueHay{clase: hayGit}
	}
	hogar := p.hogarJig()
	sacados := map[string]string{}
	if raw, err := os.ReadFile(filepath.Join(hogar, "client-sources.json")); hogar != "" && err == nil {
		_ = json.Unmarshal(raw, &sacados)
	}
	nombreValido := func(n string) bool { return reProyecto.MatchString("x/" + n) }
	for d := abs; ; d = filepath.Dir(d) {
		var marca struct {
			Folder  string `json:"folder"`
			Project string `json:"project"`
			Home    string `json:"home"`
		}
		raw, err := os.ReadFile(filepath.Join(d, ".jig", "folder.json"))
		if err == nil && json.Unmarshal(raw, &marca) == nil && marca.Folder != "" && marca.Home != "" && nombreValido(marca.Project) {
			return loQueHay{clase: hayJig, raiz: d, proyecto: marca.Project, hogar: marca.Home, trabajo: true, dentro: d != abs}
		}
		if nombreValido(sacados[d]) {
			return loQueHay{clase: hayJig, raiz: d, proyecto: sacados[d], hogar: hogar, dentro: d != abs}
		}
		if hayRepo(d) {
			return loQueHay{clase: hayGit}
		}
		if filepath.Dir(d) == d {
			return loQueHay{clase: haySinHistoria, raiz: abs}
		}
	}
}

// reposDentro son las carpetas de dentro que tienen su propio repositorio de git.
func reposDentro(raiz string) []string {
	entradas, _ := os.ReadDir(raiz)
	var repos []string
	for _, e := range entradas {
		if e.IsDir() && hayRepo(filepath.Join(raiz, e.Name())) {
			repos = append(repos, e.Name())
		}
	}
	return repos
}

// ordenDePush dice desde dónde se corre «jig push» para esa carpeta; la orden en sí es terminalid.JigPush.
func ordenDePush(hay loQueHay, remoto, destino string, mas ...string) (dir string, args []string) {
	args = terminalid.JigPush(remoto, destino, mas...)
	if hay.trabajo {
		return hay.raiz, args
	}
	return os.TempDir(), append([]string{"--project", hay.proyecto}, args...)
}

const archivoSubidasJig = "subidas_jig.json"

// destinosJig es a qué proyecto de jighub fue cada proyecto de jig. Vive en la carpeta de jh, no en la de jig.
func (p *peticion) destinosJig() map[string]recuerdo {
	m := map[string]recuerdo{}
	if raw, err := os.ReadFile(filepath.Join(p.alm.dir, archivoSubidasJig)); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

// recordarJig: si no se puede escribir, la próxima vez habrá que decir --dueno y --nombre.
func (p *peticion) recordarJig(clave string, r recuerdo) {
	m := p.destinosJig()
	m[clave] = r
	raw, err := json.MarshalIndent(m, "", "  ")
	if err == nil && p.alm.preparar() == nil {
		_ = os.WriteFile(filepath.Join(p.alm.dir, archivoSubidasJig), raw, 0o600)
	}
}

// clavesEnLaCarpeta son los archivos que jig no deja entrar por llevar claves, para decirlo antes de abrirle historia.
func clavesEnLaCarpeta(raiz string) rutasVistas {
	var v rutasVistas
	_ = filepath.WalkDir(raiz, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // lo que no se puede leer lo dirá jig
		}
		rel, errRel := filepath.Rel(raiz, ruta)
		if errRel != nil {
			return nil
		}
		if d.IsDir() {
			if carpetaQueSeSalta(d.Name()) {
				return filepath.SkipDir
			}
		} else if nombreBloqueado(filepath.ToSlash(rel)) {
			v.anota(filepath.ToSlash(rel))
		}
		return nil
	})
	return v
}

// loQueJigNoLleva son los archivos de una carpeta sin historia que «jig init» deja fuera sin decirlo: los que pasan de tope
// bytes y los enlaces simbólicos que salen de la carpeta.
func loQueJigNoLleva(raiz string, tope int64) (grandes, enlaces rutasVistas) {
	_ = filepath.WalkDir(raiz, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // lo que no se puede leer lo dirá jig
		}
		rel, errRel := filepath.Rel(raiz, ruta)
		if errRel != nil {
			return nil
		}
		switch {
		case d.IsDir():
			if carpetaQueSeSalta(d.Name()) {
				return filepath.SkipDir
			}
		case d.Type()&fs.ModeSymlink != 0:
			a, err := os.Readlink(ruta)
			if err == nil && (filepath.IsAbs(a) || !filepath.IsLocal(filepath.Join(filepath.Dir(rel), a))) {
				enlaces.anota(filepath.ToSlash(rel))
			}
		default:
			if info, err := d.Info(); err == nil && tope > 0 && info.Size() > tope {
				grandes.anota(filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return grandes, enlaces
}

// puntaDelInforme son las líneas de «## Punta» del informe que «jig push --dry-run» deja en disco: qué no puede salir.
func puntaDelInforme(salida string) []string {
	_, ruta, ok := strings.Cut(salida, "\nInforme: ")
	if !ok {
		return nil
	}
	ruta, _, _ = strings.Cut(ruta, "\n")
	raw, err := os.ReadFile(strings.TrimSpace(ruta))
	if err != nil {
		return nil
	}
	_, punta, ok := strings.Cut(string(raw), "## Punta\n")
	if !ok {
		return nil
	}
	punta, _, _ = strings.Cut(punta, "\n## ")
	var out []string
	for l := range strings.Lines(punta) {
		if l = strings.TrimSpace(l); l != "" && len(out) < 20 {
			out = append(out, "  "+l)
		}
	}
	if len(out) > 0 {
		out = append([]string{"No puede salir:"}, out...)
	}
	return out
}

// jigTexto corre una orden de jig tal cual, para enseñar lo que escribe. Si falla, la repite con --json para saber por qué.
func (p *peticion) jigTexto(dir string, args ...string) (string, error) {
	salida, errJig := p.correrJig()(p.ctx, dir, args...)
	if errJig == nil {
		return string(salida), nil
	}
	if _, err := p.jigEn(dir, args...); err != nil {
		return string(salida), err // un ensayo que dice que no trae su informe
	}
	return "", errors.New(linea(errJig.Error()))
}

func (p *peticion) correrJig() func(context.Context, string, ...string) ([]byte, error) {
	if p.e.Jig != nil {
		return p.e.Jig
	}
	return func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		return ejecutarJig(ctx, p.e.Var, dir, args...)
	}
}

// pushEnClaro dice cada «no» del contrato 307 (§7); %s es la carpeta, ya citada.
var pushEnClaro = map[string]string{
	"no_path_rules":        "Este jig pide una lista de lo que puede salir (export-scan, en la carpeta de jig). Actualízalo («jig update»): sin lista sube todo con sus filtros de claves.",
	"bad_rules":            "Una regla de tus archivos de export-scan está mal escrita.",
	"path_collision":       "Dos archivos acabarían con el mismo nombre por un renombre de tu lista de export-scan.",
	"tip_blocked":          "La versión actual tiene algo que no puede salir (una clave, un enlace simbólico o un dato privado). Quítalo con un cambio (jig start y jig land; borrarlo en tu carpeta no basta) o con una excepción en export-scan, y repite; qué archivos: jh subir %s --estado.",
	"from_git":             "El destino vino de git y no recibe historia de jig: sube a un proyecto nuevo con --nombre.",
	"not_linked_or_empty":  "El destino ya tiene historia propia: sube a un proyecto nuevo con --nombre.",
	"origin_mismatch":      "El destino está enlazado a otro proyecto de jig, no a este: comprueba la carpeta o sube a uno nuevo con --nombre.",
	"non_fast_forward":     "El destino va por delante de lo que hay aquí: comprueba que esta es la carpeta de donde salió, o sube a uno nuevo con --nombre.",
	"server_exec_on":       "El destino puede correr comandos en el servidor y así no recibe historia: apágalo en sus ajustes o pídeselo a quien lo administra.",
	"linked_receive_only":  "Ese proyecto está enlazado a su origen y solo recibe: los cambios entran en el origen y llegan con «jh subir».",
	"unlinked":             "Ese proyecto se desenlazó de su origen y ya no admite subidas: los cambios se entran en él (jh bajar).",
	"tx_not_contiguous":    "El servidor vio huecos en lo enviado. Actualiza jig («jig update») y repite.",
	"impersonation_fields": "El servidor no admite lo que este jig dice de la autoría. Actualiza jig («jig update») y repite.",
	"bad_ficha":            "El servidor no entendió la ficha de un cambio. Actualiza jig («jig update») y repite.",
	"manifest_mismatch":    "Lo que llegó no coincide con lo enviado. Repite; si sigue, avisa a quien administra la instalación.",
	"unknown_blob":         "Al servidor le falta un contenido. Repite la misma orden.",
	"needs_approval":       "Hace falta que alguien lo apruebe en jighub.",
	"token_revoked":        "Tu sesión de jig ya no vale: entra otra vez con «jig login».",
	"frozen":               "El proyecto está congelado: no entra nada hasta que lo descongelen.",
	"QuotaExceeded":        "No cabe en el cupo de almacenamiento. En Ajustes → Tu trabajo → Espacio se ve qué ocupa y cómo bajarlo; leer, clonar y borrar siguen funcionando.",
}

// errorDePush es lo que se dice cuando «jig push» no sale.
func errorDePush(err error, x string) string {
	var e *errorDeJig
	texto := err.Error()
	if errors.As(err, &e) {
		claro := pushEnClaro[e.motivo]
		if claro == "" {
			claro = pushEnClaro[e.codigo]
		}
		if claro != "" {
			return strings.ReplaceAll(claro, "%s", x) + "\njig dice: " + texto
		}
	}
	switch motivoDeJig(err) {
	case jigSinLeer:
		return "Antes de esta subida hay que leer su informe: " + terminalid.Nombre + " subir " + x +
			" --estado, y repetirla con --confirmar y el id que sale."
	case jigNoSabe:
		return "Tu jig todavía no sabe «jig push»: actualízalo con «jig update»."
	}
	return texto
}

func (p *peticion) subirConJig(hay loQueHay, visibilidad string, pedida bool) error {
	x := citar(p.args[0])
	switch {
	case p.marcas["ci"]:
		return uso("--ci solo sube repositorios de git. Un proyecto de jig se sube desde tu máquina, sin --ci.")
	case p.valores["rama"] != "":
		return uso("--rama es de git: aquí no hay ramas.")
	case hay.dentro:
		return uso("«" + linea(p.args[0]) + "» está dentro del proyecto de jig de «" + linea(hay.raiz) + "»: se subiría ese entero.\nSi es lo que quieres:\n  jh subir " + citar(hay.raiz))
	case p.soloRevisar && p.orden == "subir-varios":
		return fallo(salidaRechazo, "Va con jig, que gana a git: súbelo aparte con «jh subir "+x+"».")
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	// Un clon de este mismo jighub ya tiene allí su proyecto: no se crea otro, tampoco con --dueno o --nombre (dentro de una
	// copia jig no puede subir a ninguno).
	if hay.trabajo && esClonDe(hay.hogar, t.Remoto) {
		if err := p.entraJig(t); err != nil {
			return err
		}
		return p.subirClon(hay, t.Remoto)
	}
	clave := func(proyecto string) string { return t.Remoto + " " + p.hogarDe(hay) + " " + proyecto }
	recordado := false // jh ya llevó, o creó, esta carpeta a ese proyecto
	if hay.clase == hayJig {
		rec := p.destinosJig()[clave(hay.proyecto)]
		if rec.Org != "" && (org == "" || org == rec.Org) && (nombre == "" || nombre == rec.Nombre) {
			org, nombre, recordado = rec.Org, rec.Nombre, true
		}
	}
	if org == "" {
		org = t.Personal
	}
	if org == "" {
		return p.sinEspacioPersonal(p.tr("dónde"))
	}
	if nombre == "" {
		nombre = hay.proyecto
	}
	if nombre == "" {
		nombre = filepath.Base(hay.raiz)
	}
	if !reProyecto.MatchString(org + "/" + nombre) {
		return uso("«" + linea(org+"/"+nombre) + "» no sirve de organización/nombre: usa --nombre (letras sin acentos, números, punto, guion) o --dueno.")
	}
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
	// Un proyecto vacío que ya está solo se aprovecha si es de quien sube: lo creó jh desde aquí, está en su espacio o lo nombra.
	if ya != nil && vacio && !recordado && !strings.EqualFold(org, t.Personal) && p.valores["nombre"] == "" {
		return fallo(salidaChoque, linea(org+"/"+nombre)+" ya existe, vacío, y jh no lo creó desde esta carpeta: no se tocó nada. Si es donde quieres subirla:\n  jh subir "+
			x+" --dueno "+citar(org)+" --nombre "+citar(nombre))
	}
	// Con historia propia y sin enlazar, jig no le sube nada: se dice antes de abrir historia y de sacar un informe que no vale.
	if ya != nil && !vacio && !destino.ReceiveOnly {
		return fallo(salidaChoque, linea(org+"/"+nombre)+" ya existe, con historia propia, y no recibe la de esta carpeta: no se tocó nada. Sube a un proyecto nuevo:\n  jh subir "+
			x+" --dueno "+citar(org)+" --nombre OTRO\nPara trabajar en el que ya está: jh bajar "+citar(nombre)+" --dueno "+citar(org))
	}

	var avisos []string
	switch {
	case hay.clase == haySinHistoria:
		if repos := reposDentro(hay.raiz); len(repos) > 0 {
			avisos = append(avisos, "Dentro hay repositorios de git ("+algunas(repos, 5)+"): así van como carpetas, sin su historia. Para subir cada uno con la suya: jh subir-varios "+x)
		}
		if claves := clavesEnLaCarpeta(hay.raiz); len(claves.orden) > 0 {
			avisos = append(avisos, p.tr("Archivos de claves en la carpeta: ")+claves.texto()+". "+puedenEntrar)
		}
		grandes, enlaces := loQueJigNoLleva(hay.raiz, t.Archivo)
		if len(grandes.orden) > 0 {
			avisos = append(avisos, fmt.Sprintf(p.tr("Se quedarán fuera. Archivos de más de %d MiB en la carpeta: %s."), t.Archivo>>20, grandes.texto()))
		}
		if len(enlaces.orden) > 0 {
			avisos = append(avisos, p.tr("Se quedarán fuera. Enlaces que salen de la carpeta: ")+enlaces.texto()+".")
		}
	case hay.trabajo:
		avisos = append(avisos, p.tr("Se sube lo que ya entró con «jig land»; lo que esté sin entrar no va."))
	default:
		avisos = append(avisos, p.tr("Se sube lo que jig tiene de esta carpeta. Lo que cambiaste aquí después de «jig init» no está: los cambios entran desde una carpeta de «jig start»."))
		if claves := clavesEnLaCarpeta(hay.raiz); len(claves.orden) > 0 {
			avisos = append(avisos, p.tr("Archivos de claves en la carpeta: ")+claves.texto()+p.tr(". Si ya estaban al hacer «jig init», van en lo que se sube: solo se quedan fuera los que frenen sus reglas [scan]."))
		}
	}
	if p.soloRevisar {
		return p.diRevision(ya, 0, avisos)
	}
	if ya == nil && p.sinCrear {
		return noSeCrea(org, nombre)
	}

	// Mirar no crea ni abre historia: sin proyecto en jighub, o sin historia, no hay informe que sacar.
	if p.marcas["estado"] && (ya == nil || hay.clase == haySinHistoria) {
		return p.diSinInforme(ya, org, nombre, avisos)
	}
	if hay.clase == haySinHistoria {
		if _, err := p.jigEn(os.TempDir(), "init", hay.raiz, "--project", nombre); err != nil {
			// Con claves en la carpeta se dice aquí qué hacer.
			var no *errorDeJig
			if claves := clavesEnLaCarpeta(hay.raiz); len(claves.orden) > 0 && errors.As(err, &no) && no.codigo == "BlockedPath" {
				return fallo(salidaRechazo, "jig no abrió la historia: la carpeta tiene archivos de claves ("+claves.texto()+"). Nada salió de esta máquina.\n"+
					"Escribe sus nombres, uno por línea, en un archivo .jigignore de la carpeta y repite la orden: la subida sigue sin ellos.")
			}
			return fallo(salidaRechazo, "jig no pudo abrirle historia a la carpeta; nada salió de esta máquina: "+err.Error()+
				"\nSi ya tienes un proyecto de jig con ese nombre, repite con --nombre otro.")
		}
		if !p.json() {
			p.di("jig abrió la historia en esta máquina (proyecto %s); tu carpeta queda como está.", linea(nombre))
		}
		hay = loQueHay{clase: hayJig, raiz: hay.raiz, proyecto: nombre, hogar: p.hogarJig()}
	}
	if !p.json() {
		for _, a := range avisos {
			p.di("Aviso: %s", limpiar(a))
		}
	}
	// El proxy no deja crear proyectos por jig: se crea en jighub, vacío, y «jig push» reemplaza ese vacío (sin --new).
	creado := ya == nil
	if creado {
		if destino, err = p.crearProyecto(org, nombre, visibilidad); err != nil {
			return p.comoPoderCrear(err)
		}
		if !reProyectoJig.MatchString(destino.JigProject) {
			return fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
		}
		p.recordarJig(clave(hay.proyecto), recuerdo{Org: org, Nombre: nombre})
	}
	confirmar := p.valores["confirmar"]
	if p.marcas["estado"] || vacio && confirmar == "" {
		dir, args := ordenDePush(hay, t.Remoto, destino.JigProject, "--dry-run")
		return p.diInforme(dir, args, destino, creado, vacio, avisos)
	}
	var mas []string
	if confirmar != "" {
		mas = []string{"--confirm", confirmar}
	}
	dir, args := ordenDePush(hay, t.Remoto, destino.JigProject, mas...)
	sinEco := *p
	sinEco.err = sinRenglonDeFallo{p.err}
	resultado, err := sinEco.conAvance(p.tr("subiendo la historia"), func(q *peticion) (json.RawMessage, error) { return q.jigEn(dir, args...) })
	if err != nil {
		// La orden que se enseña lleva el destino que se dijo: sin él, repetirla iría al nombre de la carpeta.
		if p.valores["dueno"] != "" {
			x += " --dueno " + citar(org)
		}
		if p.valores["nombre"] != "" {
			x += " --nombre " + citar(nombre)
		}
		msg := "No se subió: " + errorDePush(err, x) + "\nEl proyecto " + linea(destino.Org+"/"+destino.Slug) + " existe y nada entra a medias."
		if confirmar != "" {
			msg += p.tr(" Si algo cambió desde el informe, sácalo otra vez: jh subir ") + x + " --estado"
		}
		return fallo(salidaRechazo, msg)
	}
	p.recordarJig(clave(hay.proyecto), recuerdo{Org: org, Nombre: nombre})
	if p.json() {
		crudo, err := json.Marshal(map[string]any{"project": destino, "created": creado, "upload": resultado, "warnings": avisos})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	var subido struct {
		Hasta uint64 `json:"pushed_up_to"`
		AlDia bool   `json:"up_to_date"`
	}
	if json.Unmarshal(resultado, &subido) != nil {
		return fallo(salidaOtro, "jig contestó algo que no se entiende: mira el proyecto antes de repetir.")
	}
	donde := linea(destino.Org + "/" + destino.Slug)
	if subido.AlDia {
		p.di("%s está al día: no hay cambios nuevos.", donde)
		return nil
	}
	p.di("Subido %s (%s) %s", donde, p.enClaroVisibilidad(destino.Visibility), linea(destino.URL))
	if subido.Hasta > 0 {
		p.di("El tronco llega a @%d.", subido.Hasta)
	}
	p.di("En jighub solo recibe: ahí no se entran cambios. Entran en tu jig (jig start \"tarea\" --project %s; jig land) y llegan con: jh subir %s",
		linea(hay.proyecto), x)
	if creado {
		p.di("Qué le falta para quien llega: %s proyecto salud %s", terminalid.Nombre, donde)
	}
	if _, err := exec.LookPath("jig"); err != nil {
		p.di("Primero, para escribir «jig»: export PATH=\"$HOME/.jig/bin:$PATH\" (añádelo a ~/.zshrc o ~/.bashrc).")
	}
	return nil
}

// esClonDe: «jig clone» guarda cada servidor en su hogar <jig>/remotes/<host>.
func esClonDe(hogar, remoto string) bool {
	return filepath.Base(filepath.Dir(hogar)) == "remotes" && strings.EqualFold(filepath.Base(hogar), strings.TrimPrefix(remoto, "https://"))
}

func (p *peticion) subirClon(hay loQueHay, remoto string) error {
	x := citar(p.args[0])
	comoEntra := func() string {
		if p.jigSoloRecibe(hay.proyecto) {
			return p.tr("Esta carpeta es un clon de un proyecto enlazado, que solo recibe. ") + authz.ReceiveOnlyPhrase
		}
		return p.tr("Esta carpeta es un clon de «") + linea(hay.proyecto) + p.tr("», que ya está aquí: sus cambios entran con «jig land \"por qué\"».")
	}
	if p.marcas["estado"] {
		como := comoEntra()
		if p.json() {
			return p.diSinInforme(nil, "", hay.proyecto, []string{como})
		}
		p.di("%s Lo nuevo de jighub: jh bajar %s --estado", como, x)
		return nil
	}
	var mas []string
	if v := p.valores["confirmar"]; v != "" {
		mas = []string{"--confirm", v}
	}
	dir, args := ordenDePush(hay, remoto, hay.proyecto, mas...)
	callado := *p
	callado.err = sinRenglonDeFallo{p.err} // con «no ha entrado» mentiría: aquí sí hay sesión
	resultado, err := callado.conAvance(p.tr("subiendo la historia"), func(q *peticion) (json.RawMessage, error) { return q.jigEn(dir, args...) })
	if err != nil {
		// Dentro de una copia jig busca la sesión en la carpeta de la copia y no la halla aunque exista (entraJig ya la comprobó):
		// repetir «jig login» no cambia nada, y desde una copia no hay nada que subir.
		if motivoDeJig(err) == jigSinSesion {
			return fallo(salidaRechazo, "No se subió nada. "+comoEntra())
		}
		return fallo(salidaRechazo, "No se subió: "+errorDePush(err, x)+"\n"+comoEntra())
	}
	if p.json() {
		return escribeJSON(p.e.Salida, p.ocultos, resultado)
	}
	var subido struct {
		Hasta uint64 `json:"pushed_up_to"`
		AlDia bool   `json:"up_to_date"`
	}
	if json.Unmarshal(resultado, &subido) != nil {
		return fallo(salidaOtro, "jig contestó algo que no se entiende: mira el proyecto antes de repetir.")
	}
	if subido.AlDia {
		p.di("%s está al día: no hay cambios nuevos.", linea(hay.proyecto))
		return nil
	}
	p.di("Subido %s; el tronco llega a @%d.", linea(hay.proyecto), subido.Hasta)
	return nil
}

// sinRenglonDeFallo no repite el renglón con que jig cuenta su fallo: nombra órdenes de jig, y jh lo dice después con las
// suyas (errorDePush).
type sinRenglonDeFallo struct{ w io.Writer }

func (s sinRenglonDeFallo) Write(b []byte) (int, error) {
	if bytes.HasPrefix(b, []byte("jig push:")) {
		return len(b), nil
	}
	return s.w.Write(b)
}

// soloRecibe dice si el proyecto de esa ruta de la API está enlazado (`jig push`): aquí no se le entran cambios. Sin
// respuesta, no: lo dirá quien reciba el cambio.
func (p *peticion) soloRecibe(ruta string) bool {
	var x struct {
		ReceiveOnly bool `json:"receive_only"`
	}
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	return err == nil && json.Unmarshal(datos, &x) == nil && x.ReceiveOnly
}

// jigSoloRecibe es soloRecibe para quien solo sabe cómo se llama el proyecto en jig.
func (p *peticion) jigSoloRecibe(deJig string) bool {
	proyecto, err := p.proyectoDelDeJig(deJig)
	if err != nil {
		return false
	}
	org, nombre, _ := strings.Cut(proyecto, "/")
	return p.soloRecibe("/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre))
}

// hogarDe es el hogar de jig que guarda lo de la carpeta; sin historia todavía, el que usaría «jig init».
func (p *peticion) hogarDe(hay loQueHay) string {
	if hay.hogar != "" {
		return hay.hogar
	}
	return p.hogarJig()
}

// diSinInforme es «--estado» cuando aún no hay proyecto o historia: no toca nada.
func (p *peticion) diSinInforme(ya *proyectoSubido, org, nombre string, avisos []string) error {
	if p.json() {
		crudo, err := json.Marshal(map[string]any{"state": estadoSinSubir, "project": ya, "warnings": avisos})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	for _, a := range avisos {
		p.di("Aviso: %s", limpiar(a))
	}
	p.di("Sin subir. «jh subir %s» lo lleva a %s y antes enseña el informe de lo que saldría. No se tocó nada.", citar(p.args[0]), linea(org+"/"+nombre))
	return nil
}

// diInforme enseña lo que «jig push --dry-run» dice que saldría. No sube nada.
func (p *peticion) diInforme(dir string, args []string, destino proyectoSubido, creado, vacio bool, avisos []string) error {
	x, donde := citar(p.args[0]), linea(destino.Org+"/"+destino.Slug)
	hecho := p.tr("No se subió nada.")
	switch {
	case creado:
		hecho = p.tr("Se creó ") + donde + " (" + p.enClaroVisibilidad(destino.Visibility) + p.tr("), vacío; no se subió nada.")
	case vacio:
		hecho = donde + p.tr(" ya estaba creado, vacío. No se subió nada.")
	}
	noSale := func(err error) error {
		return fallo(salidaRechazo, errorDePush(err, x)+"\n"+hecho)
	}
	if p.json() {
		informe, err := p.jigEn(dir, args...)
		if err != nil {
			return noSale(err)
		}
		estado := estadoPorSubir
		if vacio {
			estado = estadoSinSubir
		}
		crudo, err := json.Marshal(map[string]any{"state": estado, "project": destino, "created": creado, "report": informe, "warnings": avisos})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	informe, err := p.jigTexto(dir, args...)
	for l := range strings.Lines(informe) {
		p.di("%s", limpiar(strings.TrimRight(l, "\r\n")))
	}
	if err != nil {
		for _, l := range loQueNoSale(err, informe) {
			p.di("%s", limpiar(l))
		}
		return noSale(err)
	}
	orden := "jh subir " + x
	for _, o := range []string{"dueno", "nombre", "visibilidad"} {
		if v := p.valores[o]; v != "" {
			orden += fmt.Sprintf(" --%s %s", o, citar(v))
		}
	}
	if !vacio {
		p.di("%s Para subirlo: %s (si jig pide el id del informe, añade --confirmar ID)", hecho, orden)
		return nil
	}
	p.di("%s Para subirlo, con el id de ese informe:\n  %s --confirmar ID", hecho, orden)
	return nil
}
