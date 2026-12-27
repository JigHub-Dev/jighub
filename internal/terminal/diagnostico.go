package terminal

// `jh doctor [org/proyecto | carpeta]`: «no me funciona, ¿qué hago?». Mira, sin cambiar nada, lo que falla en la primera
// media hora (la dirección y su certificado, el reloj, la sesión de jh y la de jig, el jig y el jigd que hay, dónde se
// puede crear, el cupo; con un proyecto, si se puede leer y escribir en él; con una carpeta, cómo está su repositorio
// frente al proyecto) y da con cada problema la orden que lo arregla, una línea por comprobación. No lee ni enseña tokens
// ni claves: de jig solo mira qué servidores tienen sesión y le pregunta si llega a ellos. Las comprobaciones de la
// carpeta son las de «jh subir», corrido solo para mirar.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

const (
	diagBien  = "ok"
	diagAviso = "warning"
	diagFalla = "error"
	diagNada  = "skipped"

	plazoDiagnostico = 10 * time.Second
	maxInstalador    = 64 << 10
	maxOrgsMiradas   = 30
	// ventanaDPoP es la que jigd trae de fábrica (`dpop_window_s`): con el reloj más lejos, rechaza las pruebas de jig.
	ventanaDPoP = time.Minute
)

var (
	reVersionJig   = regexp.MustCompile(`(?m)^jig \d+(?:\.\d+)*(?: \(tronco @v?(\d+)(?:(?:@|-r)(\d+))?\))?\s*$`)
	reVersionJigd  = regexp.MustCompile(`(?m)^jigd \d+(?:\.\d+)*(?: \(tronco @v?(\d+)(?:(?:@|-r)(\d+))?\))?\s*$`)
	reInstaladorV  = regexp.MustCompile(`(?m)^JIG_DEFAULT_VERSION='(\d+)(?:-r(\d+))?'\s*$`)
	reNombreHost   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	reAbierta      = regexp.MustCompile(`(?s)^(.+?) lo pueden abrir otras cuentas.*chmod (\d{3})`)
	reOrdenDeAviso = regexp.MustCompile(`^(?:jh|jig|git|curl) `)
	// Las que un mensaje trae dentro de una frase: entre comillas, entre paréntesis o tras «Para quitarlos:».
	reOrdenEnFrase    = regexp.MustCompile(`«((?:jh|jig|git) [^»]+)»|\((git filter-repo [^()]+)\)|Para quitarl[oa]s: (git [^\n]+)`)
	reOtraVisibilidad = regexp.MustCompile(`--visibilidad (private|internal|public)`)
)

func ordenesDiagnostico() []orden {
	return []orden{
		{ruta: "doctor", args: "[org/proyecto | carpeta]", opts: "[--dueno ORG] [--nombre N] [--rama R]", mas: 1, valores: []string{"dueno", "nombre", "rama"}, hacer: (*peticion).diagnostico,
			ayuda: "«No me funciona, ¿qué hago?»: comprueba sin cambiar nada el servidor y su certificado, el reloj, tu sesión de jh y la de jig, el\njig y el jigd de esta máquina (sin jigd, «jig clone» falla), dónde puedes crear proyectos y el cupo. Con un proyecto\n(jh doctor acme/web) dice si puedes leerlo y escribir en él; con una carpeta (jh doctor . o ./una/ruta), cómo está su\nrepositorio de git frente al proyecto, igual que «subir --estado». Una línea por comprobación, con la orden que lo arregla.\nFunciona sin haber entrado; para mirar una dirección, --servidor <dirección>. Salida 0 si no hay fallos."},
	}
}

type comprobacion struct {
	ID       string   `json:"id"`
	Estado   string   `json:"status"`
	Servidor string   `json:"server,omitempty"`
	Mensaje  string   `json:"message"`
	Arreglo  []string `json:"fix,omitempty"` // con «ok», lo que sigue

	salida int
}

type orgMirada struct {
	Servidor  string `json:"server"`
	Org       string `json:"org"`
	Rol       string `json:"role,omitempty"`
	Crear     *bool  `json:"can_create_projects"` // nil: no se pudo mirar
	Porque    string `json:"reason,omitempty"`
	Proyectos *int   `json:"projects_left"`
	EspacioMB *int   `json:"storage_left_mb"`
}

type carpetaMirada struct {
	Ruta     string          `json:"path"`
	Estado   string          `json:"state,omitempty"`
	Org      string          `json:"org,omitempty"`
	Nombre   string          `json:"name,omitempty"`
	Proyecto *proyectoSubido `json:"project,omitempty"`
}

type informeDiagnostico struct {
	Bien    bool            `json:"ok"`
	Fallas  int             `json:"errors"`
	Avisos  int             `json:"warnings"`
	Cosas   []*comprobacion `json:"checks"`
	Orgs    []orgMirada     `json:"organizations"`
	Carpeta *carpetaMirada  `json:"folder,omitempty"`
}

// servidorMirado es lo que se sabe de un jighub según se va mirando.
type servidorMirado struct {
	base   string
	alm    almacen
	errAlm error // lo guardado no se puede usar

	llega      bool
	sesion     bool
	agente     bool // el token es de un agente
	jig        bool // jig tiene sesión en su dirección de jig
	jhNuevo    string
	instalador []uint64 // la versión de jig que reparte; nil: no la publica
	topes      topesSubida
}

type jigDeAqui struct {
	ruta    string // el que usa jh
	version []uint64
	sirve   bool
}

type diagnostico struct {
	p   *peticion
	inf informeDiagnostico
}

func (d *diagnostico) pon(c comprobacion) { d.inf.Cosas = append(d.inf.Cosas, &c) }

func (d *diagnostico) bien(id, base, msg string, sigue ...string) {
	d.pon(comprobacion{ID: id, Estado: diagBien, Servidor: base, Mensaje: msg, Arreglo: sigue})
}

func (d *diagnostico) aviso(id, base, msg string, arreglo ...string) {
	d.pon(comprobacion{ID: id, Estado: diagAviso, Servidor: base, Mensaje: msg, Arreglo: arreglo})
}

func (d *diagnostico) falla(salida int, id, base, msg string, arreglo ...string) {
	d.pon(comprobacion{ID: id, Estado: diagFalla, Servidor: base, Mensaje: msg, Arreglo: arreglo, salida: salida})
}

func (d *diagnostico) salta(id, base, msg string) {
	d.pon(comprobacion{ID: id, Estado: diagNada, Servidor: base, Mensaje: msg})
}

func (p *peticion) diagnostico() error {
	carpeta, proyecto := "", ""
	if len(p.args) > 0 {
		// «acme/web» es un proyecto; una carpeta así se escribe «./acme/web».
		if reProyecto.MatchString(p.args[0]) {
			proyecto = p.args[0]
		} else {
			carpeta = p.args[0]
		}
	}
	if carpeta == "" && (p.valores["dueno"] != "" || p.valores["nombre"] != "" || p.valores["rama"] != "") {
		return uso("--dueno, --nombre y --rama van con una carpeta: " + terminalid.Nombre + " doctor .")
	}
	d := &diagnostico{p: p, inf: informeDiagnostico{Cosas: []*comprobacion{}, Orgs: []orgMirada{}}}
	servidores, err := d.servidores()
	if err != nil {
		return err
	}
	for _, s := range servidores {
		d.red(s)
	}
	d.entorno()
	d.git()
	jig := d.jig(servidores)
	d.jigd(jig, servidores)
	for _, s := range servidores {
		d.cuenta(s)
		d.jigDelServidor(s, jig)
		d.organizaciones(s)
	}
	if proyecto != "" {
		d.proyecto(proyecto, servidores)
	}
	if carpeta != "" {
		d.carpeta(carpeta, servidores)
	}
	return d.informar()
}

// ---- de qué jighub ----

func (d *diagnostico) servidores() ([]*servidorMirado, error) {
	p := d.p
	uno := func(base string) []*servidorMirado {
		s := &servidorMirado{base: base, alm: p.alm.de(base)}
		return []*servidorMirado{s}
	}
	if p.fija != nil { // el token del entorno manda, como en las demás órdenes
		d.bien("servidor", p.fija.Servidor, d.p.tr("Se usa el token del entorno contra ")+p.fija.Servidor+" ("+variableServidor+").")
		return uno(p.fija.Servidor), nil
	}
	if v, ok := p.valores["servidor"]; ok {
		base, err := servidor(v)
		if err != nil {
			return nil, err
		}
		return uno(base), nil
	}
	base, err := p.servidorDeLaCarpeta()
	if err != nil {
		d.falla(salidaOtro, "servidor", "", err.Error())
	} else if base != "" {
		d.bien("servidor", base, d.p.tr("En esta carpeta se usa ")+base+" («"+terminalid.Nombre+d.p.tr(" servidor soltar» lo quita)."))
		return uno(base), nil
	}
	hay, err := p.alm.guardadas()
	if err != nil {
		d.falla(salidaSesion, "sesion", "", err.Error(), arregloDePermisos(err.Error())...)
		return nil, nil
	}
	var out []*servidorMirado
	for _, g := range hay {
		if g.s.Servidor == "" {
			d.falla(salidaSesion, "sesion", "", g.err.Error(), arregloDePermisos(g.err.Error())...)
			continue
		}
		out = append(out, &servidorMirado{base: g.s.Servidor, alm: g.alm, errAlm: g.err})
	}
	if len(hay) == 0 {
		var arreglo []string
		for _, b := range d.sesionesDeJig() {
			arreglo = append(arreglo, terminalid.Nombre+" entrar "+b)
		}
		msg := d.p.tr("No has entrado en ningún jighub con ") + terminalid.Nombre + "."
		if len(arreglo) == 0 {
			msg += d.p.tr(" Usa la dirección del tuyo (la que abres en el navegador).")
			arreglo = []string{terminalid.Nombre + d.p.tr(" entrar <dirección de tu jighub>")}
		} else {
			msg += d.p.tr(" jig ya tiene sesión en la dirección de abajo.")
		}
		d.falla(salidaSesion, "sesion", "", msg, arreglo...)
	}
	return out, nil
}

// sesionesDeJig son los jighub de las sesiones que jig guardó: el emisor de cada session.json, que es la dirección de la web
// (la carpeta lleva la de jigd, que puede ser otra). Ese archivo no tiene tokens: jig los guarda aparte.
func (d *diagnostico) sesionesDeJig() []string {
	casa := d.p.e.Var("HOME")
	if casa == "" {
		return nil
	}
	raiz := filepath.Join(casa, ".jig", "remotes")
	entradas, _ := os.ReadDir(raiz)
	var out []string
	for _, x := range entradas {
		datos, err := os.ReadFile(filepath.Join(raiz, x.Name(), "session.json"))
		if err != nil {
			continue
		}
		var s struct {
			Issuer string `json:"issuer"`
		}
		_ = json.Unmarshal(datos, &s)
		base, err := servidor(s.Issuer) // sin emisor legible, la de la carpeta
		if err != nil {
			base, err = servidor("https://" + x.Name())
		}
		if err == nil && !slices.Contains(out, base) {
			out = append(out, base)
		}
	}
	return out
}

func arregloDePermisos(msg string) []string {
	if m := reAbierta.FindStringSubmatch(msg); m != nil {
		return []string{"chmod " + m[2] + " " + citar(m[1])}
	}
	return nil
}

// ---- la red ----

// traer es un GET sin token, sin repetir y con poco plazo; el error llega como lo dio la red.
func (d *diagnostico) traer(base, ruta string) (int, []byte, http.Header, error) {
	ctx, cortar := context.WithTimeout(d.p.ctx, plazoDiagnostico)
	defer cortar()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ruta, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("User-Agent", agenteHTTP())
	res, err := clienteHTTP(base, d.p.e.Transporte).Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxInstalador))
	return res.StatusCode, datos, res.Header, err
}

func (d *diagnostico) red(s *servidorMirado) {
	estado, datos, cab, err := d.traer(s.base, rutaVersion)
	if err != nil {
		msg, arreglo := d.problemaDeRed(s.base, err)
		d.falla(salidaServidor, "servidor", s.base, msg, arreglo...)
		return
	}
	if estado == http.StatusBadGateway || estado == http.StatusServiceUnavailable || estado == http.StatusGatewayTimeout {
		d.falla(salidaServidor, "servidor", s.base, fmt.Sprintf(d.p.tr("%s contesta %d: la instalación está parada o en mantenimiento. Espera y repite; si sigue, avisa a quien la administra."), s.base, estado),
			"curl -i "+citar(s.base+"/salud"))
		return
	}
	s.llega = true
	d.bien("servidor", s.base, fmt.Sprintf(d.p.tr("%s contesta."), s.base))
	if estado == http.StatusOK {
		var x struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(datos, &x) == nil && reVersionPublicada.MatchString(x.Version) {
			s.jhNuevo = x.Version
		}
	}
	if hora, err := http.ParseTime(cab.Get("Date")); err == nil {
		d.reloj(s.base, d.p.e.Ahora().Sub(hora).Abs())
	}
	if estado, datos, _, err := d.traer(s.base, "/install.sh"); err == nil && estado == http.StatusOK {
		if m := reInstaladorV.FindSubmatch(datos); m != nil {
			s.instalador = numerosDeJig(string(m[1]), string(m[2]))
		}
	}
}

// reloj: cada petición de jig lleva una prueba DPoP con su hora.
func (d *diagnostico) reloj(base string, desfase time.Duration) {
	arreglo := "sudo timedatectl set-ntp true"
	if strings.Contains(strings.ToLower(d.p.e.Sistema), "darwin") {
		arreglo = "sudo sntp -sS time.apple.com"
	}
	msg := fmt.Sprintf(d.p.tr("El reloj de esta máquina va %d s descuadrado del servidor"), int(desfase/time.Second))
	switch {
	case desfase > ventanaDPoP:
		d.falla(salidaSesion, "reloj", base, msg+d.p.tr(": jigd rechaza lo que pasa de 60 s (DPoP) y «jig clone», «sync» y «land» fallan."), arreglo)
	case desfase > ventanaDPoP/2:
		d.aviso("reloj", base, msg+d.p.tr(": pasados 60 s jigd rechaza las peticiones de jig (DPoP)."), arreglo)
	default:
		d.bien("reloj", base, d.p.tr("El reloj va a la par del servidor."))
	}
}

// problemaDeRed dice por qué no se llega a base y con qué se arregla.
func (d *diagnostico) problemaDeRed(base string, err error) (string, []string) {
	u, _ := url.Parse(base)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	var red *url.Error
	if errors.As(err, &red) {
		err = red.Err
	}
	curl := "curl -v " + citar(base+"/salud")
	var nombre *net.DNSError
	var certificado *tls.CertificateVerificationError
	var lento net.Error
	switch {
	case errors.As(err, &nombre):
		return d.p.tr("El nombre ") + host + d.p.tr(" no se resuelve: mira que la dirección esté bien escrita y revisa la red, el DNS o la VPN."),
			[]string{"nslookup " + citar(host), terminalid.Nombre + " entrar https://la-direccion-correcta"}
	case errors.As(err, &certificado):
		return d.problemaDeCertificado(base, host, certificado)
	case errors.Is(err, syscall.ECONNREFUSED):
		return d.p.tr("En ") + base + d.p.tr(" no escucha nadie (conexión rechazada): la instalación está parada o el puerto no es ese."), []string{curl}
	case errors.As(err, &lento) && lento.Timeout():
		return base + d.p.tr(" no contestó a tiempo: revisa la red, la VPN o el cortafuegos.") + d.proxy(), []string{curl}
	case strings.Contains(err.Error(), "HTTP response to HTTPS client"):
		return base + d.p.tr(" habla HTTP sin cifrar donde se esperaba HTTPS: entra con la dirección https del proxy de la instalación."), []string{curl}
	}
	return d.p.tr("No se pudo hablar con ") + base + ": " + linea(err.Error()) + "." + d.proxy(), []string{curl}
}

func (d *diagnostico) proxy() string {
	if d.p.e.Var("HTTPS_PROXY") != "" || d.p.e.Var("https_proxy") != "" {
		return d.p.tr(" Tienes HTTPS_PROXY puesto: las peticiones pasan por ese proxy (prueba «unset HTTPS_PROXY»).")
	}
	return ""
}

func (d *diagnostico) problemaDeCertificado(base, host string, e *tls.CertificateVerificationError) (string, []string) {
	var deNombre x509.HostnameError
	var deAutoridad x509.UnknownAuthorityError
	var invalido x509.CertificateInvalidError
	switch {
	case errors.As(e.Err, &deNombre) && deNombre.Certificate != nil:
		nombres := deNombre.Certificate.DNSNames
		msg := d.p.tr("El certificado de ") + base + d.p.tr(" es de otro nombre (") + algunas(nombres, 4) + d.p.tr("), no de ") + host + "."
		if i := slices.IndexFunc(nombres, reNombreHost.MatchString); i >= 0 {
			return msg + d.p.tr(" Entra con el nombre del certificado."), []string{terminalid.Nombre + " entrar https://" + nombres[i]}
		}
		return msg + d.p.tr(" Usa la dirección exacta de tu jighub."), nil
	case errors.As(e.Err, &invalido) && invalido.Reason == x509.Expired && invalido.Cert != nil:
		return fmt.Sprintf(d.p.tr("El certificado de %s está fuera de fecha: vale del %s al %s. Mira la hora de esta máquina; si está bien, lo renueva quien administra la instalación."),
			base, invalido.Cert.NotBefore.Format(time.DateOnly), invalido.Cert.NotAfter.Format(time.DateOnly)), []string{"date"}
	case errors.As(e.Err, &deAutoridad):
		emisor := ""
		if len(e.UnverifiedCertificates) > 0 {
			emisor = d.p.tr(" (emitido por «") + linea(e.UnverifiedCertificates[0].Issuer.CommonName) + "»)"
		}
		confiar := []string{"sudo cp autoridad.pem /usr/local/share/ca-certificates/jighub.crt && sudo update-ca-certificates"}
		if strings.Contains(strings.ToLower(d.p.e.Sistema), "darwin") {
			confiar = []string{"sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain autoridad.pem"}
		}
		// La dirección de jig no es la de la web y sin confiar en el certificado no se puede preguntar.
		return d.p.tr("El certificado de ") + base + emisor + d.p.tr(" lo firma una autoridad que esta máquina no conoce. Pide a quien administra la instalación su certificado de autoridad (autoridad.pem) y confía en él. jig además lo puede recibir al entrar, con la dirección de jig (no la de la web), que este mismo diagnóstico dice cuando el certificado ya se acepte."),
			append(confiar, "jig login DIRECCION_DE_JIG --ca autoridad.pem")
	}
	return d.p.tr("El certificado de ") + base + d.p.tr(" no se acepta: ") + linea(e.Err.Error()) + ".", []string{"curl -v " + citar(base+"/salud")}
}

// ---- esta máquina ----

func (d *diagnostico) entorno() {
	if d.p.e.Var("JIG_TOKEN_FILE") != "" {
		d.aviso("entorno", "", d.p.tr("JIG_TOKEN_FILE está puesto: jig usa ese token y no la sesión de «jig login». Si no es a propósito, quítalo."), "unset JIG_TOKEN_FILE")
	}
	if d.p.e.Var(variableConfig) != "" {
		d.bien("entorno", "", variableConfig+d.p.tr(" está puesto: la sesión de ")+terminalid.Nombre+d.p.tr(" se guarda en ")+linea(d.p.alm.dir)+".")
	}
}

// enPath es el primer ejecutable con ese nombre del PATH; «» si no está.
func (d *diagnostico) enPath(nombre string) string {
	for _, dir := range filepath.SplitList(d.p.e.Var("PATH")) {
		if dir == "" {
			continue
		}
		if ruta, err := exec.LookPath(filepath.Join(dir, nombre)); err == nil {
			return ruta
		}
	}
	return ""
}

// salidaDePrograma corre un programa en una carpeta neutra y devuelve lo que escribe.
func (d *diagnostico) salidaDePrograma(ruta string, args ...string) (string, error) {
	ctx, cortar := context.WithTimeout(d.p.ctx, plazoDiagnostico)
	defer cortar()
	cmd := exec.CommandContext(ctx, ruta, args...)
	cmd.Dir, cmd.Env = os.TempDir(), entornoJig(ctx)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

var reVersionGit = regexp.MustCompile(`git version (\d+)\.(\d+)`)

// git es opcional: su falta, o una versión que no sirva, se cuenta sin aviso ni fallo.
func (d *diagnostico) git() {
	ruta := d.enPath("git")
	if ruta == "" {
		d.salta("git", "", d.p.tr("Sin git: no hace falta, salvo que quieras usar «")+terminalid.Nombre+d.p.tr(" subir» o «bajar --git» con un repositorio de git."))
		return
	}
	out, err := d.salidaDePrograma(ruta, "--version")
	m := reVersionGit.FindStringSubmatch(out)
	if err != nil || m == nil {
		d.salta("git", "", d.p.tr("git está en ")+linea(ruta)+d.p.tr(" pero no arranca; solo importa si quieres usar git."))
		return
	}
	mayor, _ := strconv.Atoi(m[1])
	menor, _ := strconv.Atoi(m[2])
	if mayor < 2 || mayor == 2 && menor < 31 {
		d.salta("git", "", fmt.Sprintf(d.p.tr("git %d.%d: «")+terminalid.Nombre+d.p.tr(" subir» pide 2.31 o posterior; solo importa si quieres usar git."), mayor, menor))
		return
	}
	d.bien("git", "", fmt.Sprintf("git %d.%d.", mayor, menor))
}

func numerosDeJig(cambio, corte string) []uint64 {
	n, err := strconv.ParseUint(cambio, 10, 64)
	if err != nil {
		return nil
	}
	r, _ := strconv.ParseUint(corte, 10, 64)
	return []uint64{n, r}
}

func textoDeJig(v []uint64) string {
	if len(v) != 2 {
		return "@?"
	}
	if v[1] > 0 {
		return fmt.Sprintf("@%d-r%d", v[0], v[1])
	}
	return fmt.Sprintf("@%d", v[0])
}

// versionDeJig es la de ese ejecutable; falso si no contesta como jig.
func (d *diagnostico) versionDeJig(ruta string) ([]uint64, bool) {
	if out, err := d.salidaDePrograma(ruta, "--version", "--json"); err == nil {
		if v := versionDicha(out); v != nil {
			return v, true
		}
	}
	out, err := d.salidaDePrograma(ruta, "--version")
	m := reVersionJig.FindStringSubmatch(out)
	if err != nil || m == nil {
		return nil, false
	}
	return numerosDeJig(m[1], m[2]), true
}

// ponerEnElPath son las órdenes que dejan ~/.jig/bin delante en esta terminal y en las siguientes.
func (d *diagnostico) ponerEnElPath() []string {
	const exportar = `export PATH="$HOME/.jig/bin:$PATH"`
	switch filepath.Base(d.p.e.Var("SHELL")) {
	case "fish":
		return []string{"fish_add_path ~/.jig/bin"}
	case "bash":
		// En macOS la terminal abre bash como sesión de entrada, que no lee ~/.bashrc.
		rc := "~/.bashrc"
		if runtime.GOOS == "darwin" {
			rc = "~/.bash_profile"
		}
		return []string{"echo '" + exportar + "' >> " + rc, exportar}
	case "zsh":
		return []string{"echo '" + exportar + "' >> ~/.zshrc", exportar}
	}
	return []string{"echo '" + exportar + "' >> ~/.profile", exportar}
}

// instalarJig son las órdenes que ponen (o, con actualizar, renuevan) el jig que reparte la instalación.
func instalarJig(servidores []*servidorMirado, actualizar bool) []string {
	for _, s := range servidores {
		if s.instalador == nil {
			continue
		}
		curl := "curl -fsSL " + citar(s.base+"/install.sh") + " | sh"
		if actualizar {
			curl += " -s -- --update"
		}
		return []string{curl}
	}
	return nil
}

// enLa encabeza un aviso sobre una organización: «En x» en español, «x:» en inglés.
func (d *diagnostico) enLa(org string) string {
	if d.p.ingles {
		return linea(org) + ":"
	}
	return "En " + linea(org)
}

// sinInstalador es lo que se dice cuando no hay de dónde bajar jig.
func (d *diagnostico) sinInstalador(servidores []*servidorMirado) string {
	if slices.ContainsFunc(servidores, func(s *servidorMirado) bool { return s.llega }) {
		return d.p.tr(" Tu jighub no reparte jig: está en https://github.com/jighub-dev/jig (o pídelo a quien administra la instalación).")
	}
	return d.p.tr(" Se instala desde tu jighub: curl -fsSL <dirección de tu jighub>/install.sh | sh")
}

func (d *diagnostico) jig(servidores []*servidorMirado) jigDeAqui {
	var j jigDeAqui
	enPath, propio := d.enPath("jig"), ""
	if casa := d.p.e.Var("HOME"); casa != "" {
		if ruta, err := exec.LookPath(filepath.Join(casa, ".jig", "bin", "jig")); err == nil {
			propio = ruta
		}
	}
	j.ruta = enPath
	if j.ruta == "" {
		j.ruta = propio
	}
	if j.ruta == "" {
		msg, arreglo := d.p.tr("No está jig en esta máquina."), instalarJig(servidores, false)
		if arreglo == nil {
			msg += d.sinInstalador(servidores)
		} else {
			arreglo = append(arreglo, d.ponerEnElPath()...)
		}
		d.falla(salidaOtro, "jig", "", msg, arreglo...)
		return j
	}
	version, es := d.versionDeJig(j.ruta)
	if !es {
		d.falla(salidaOtro, "jig", "", d.p.tr("Lo que hay en ")+linea(j.ruta)+d.p.tr(" no arranca o no es jig (otro programa con el mismo nombre)."),
			append([]string{"which -a jig"}, d.ponerEnElPath()...)...)
		return j
	}
	j.version = version
	ayuda, err := d.salidaDePrograma(j.ruta, "git", "--help")
	if err != nil || !strings.Contains(ayuda, "git upload") {
		msg, arreglo := d.p.tr("El jig de ")+linea(j.ruta)+" ("+textoDeJig(version)+d.p.tr(") es demasiado viejo: no sabe «jig git upload»."), instalarJig(servidores, true)
		if arreglo == nil {
			msg += d.sinInstalador(servidores)
		}
		d.falla(salidaOtro, "jig", "", msg, arreglo...)
		return j
	}
	j.sirve = true
	d.bien("jig", "", "jig "+textoDeJig(version)+d.p.tr(" en ")+linea(j.ruta)+".")
	switch {
	case enPath == "":
		d.aviso("path", "", d.p.tr("jig está en ~/.jig/bin pero no en tu PATH: ")+terminalid.Nombre+d.p.tr(" lo encuentra, y al escribir «jig» sale «command not found»."), d.ponerEnElPath()...)
	case propio != "" && !elMismoEjecutable(enPath, propio):
		if otra, ok := d.versionDeJig(propio); ok && slices.Compare(otra, version) > 0 {
			d.aviso("path", "", d.p.tr("En tu PATH manda un jig más viejo (")+linea(enPath)+", "+textoDeJig(version)+d.p.tr(") que el de ~/.jig/bin (")+textoDeJig(otra)+").", d.ponerEnElPath()...)
		}
	}
	return j
}

// programa es la ruta si se puede ejecutar; «» si no.
func programa(ruta string) string {
	if r, err := exec.LookPath(ruta); err == nil {
		return r
	}
	return ""
}

// jigd es el que jig arranca en esta máquina para un clon: sin él, «jig clone» falla. Se busca donde lo busca jig
// (JIG_JIGD, junto a jig, el PATH). jigd no tiene «--version»: se le pide igual para ver que arranca, y contesta que no
// conoce la opción y sale sin hacer nada.
func (d *diagnostico) jigd(j jigDeAqui, servidores []*servidorMirado) {
	const sinEl = ": sin él «jig clone» falla (jig lo arranca en tu máquina)."
	casa := d.p.e.Var("HOME")
	ruta, junto := "", false
	switch puesto := d.p.e.Var("JIG_JIGD"); {
	case puesto != "":
		if strings.ContainsRune(puesto, filepath.Separator) {
			ruta = programa(puesto)
		} else {
			ruta = d.enPath(puesto)
		}
		if ruta == "" {
			d.falla(salidaOtro, "jigd", "", d.p.tr("JIG_JIGD apunta a ")+linea(puesto)+d.p.tr(", que no es un programa")+d.p.tr(sinEl), "unset JIG_JIGD")
			return
		}
	case j.ruta != "":
		destino, err := filepath.EvalSymlinks(j.ruta)
		if err != nil {
			destino = j.ruta
		}
		if ruta = programa(filepath.Join(filepath.Dir(destino), "jigd")); ruta != "" {
			junto = true
		} else {
			ruta = d.enPath("jigd")
		}
	default:
		if ruta = d.enPath("jigd"); ruta == "" && casa != "" {
			ruta = programa(filepath.Join(casa, ".jig", "bin", "jigd"))
		}
	}
	// El instalador deja los dos juntos en ~/.jig/bin; si ya hay algo, hace falta --update.
	reinstalar := func() []string {
		arreglo := instalarJig(servidores, j.ruta != "")
		if arreglo != nil && (casa == "" || filepath.Dir(j.ruta) != filepath.Join(casa, ".jig", "bin")) {
			arreglo = append(arreglo, d.ponerEnElPath()...)
		}
		return arreglo
	}
	if ruta == "" {
		msg, arreglo := d.p.tr("No está jigd")+d.p.tr(sinEl), reinstalar()
		if arreglo == nil {
			msg += d.sinInstalador(servidores)
		}
		d.falla(salidaOtro, "jigd", "", msg, arreglo...)
		return
	}
	out, err := d.salidaDePrograma(ruta, "--version", "--json")
	var sale *exec.ExitError
	if err != nil && !(errors.As(err, &sale) && bytes.HasPrefix(sale.Stderr, []byte("jigd:"))) {
		d.falla(salidaOtro, "jigd", "", d.p.tr("jigd está en ")+linea(ruta)+d.p.tr(" pero no arranca (de otro sistema, dañado o no es jigd)")+d.p.tr(sinEl), reinstalar()...)
		return
	}
	msg := "jigd" + d.p.tr(" en ") + linea(ruta)
	suya := versionDicha(out)
	if m := reVersionJigd.FindStringSubmatch(out); m != nil { // la 313 no atiende a --json
		suya = numerosDeJig(m[1], m[2])
	}
	switch {
	case suya != nil:
		msg = "jigd " + textoDeJig(suya) + d.p.tr(" en ") + linea(ruta)
	case junto && j.version != nil:
		msg += d.p.tr(", junto a tu jig (") + textoDeJig(j.version) + ")"
	}
	if j.ruta != "" && !junto && d.p.e.Var("JIG_JIGD") == "" {
		d.aviso("jigd", "", msg+d.p.tr(": no está junto a tu jig (")+linea(j.ruta)+d.p.tr(") y puede ser de otra versión."), reinstalar()...)
		return
	}
	// «jig --version» añade la del jigd que está en marcha, sin arrancar ninguno.
	if j.ruta != "" && j.version != nil {
		dice, _ := d.salidaDePrograma(j.ruta, "--version", "--json")
		if v := versionEnMarcha(dice); v != nil && slices.Compare(v, j.version) != 0 {
			d.aviso("jigd", "", msg+d.p.tr(". El que está en marcha es ")+textoDeJig(v)+d.p.tr(" y tu jig ")+textoDeJig(j.version)+d.p.tr(": páralo y el siguiente arranca al día."), "pkill -x jigd")
			return
		}
	}
	d.bien("jigd", "", msg+".")
}

func elMismoEjecutable(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// ---- cada jighub ----

func (d *diagnostico) cuenta(s *servidorMirado) {
	p := d.p
	entrar := terminalid.Nombre + " entrar " + citar(s.base)
	if Version != "dev" && masNueva(s.jhNuevo, Version) {
		d.aviso("jh", s.base, d.p.tr("Hay un ")+terminalid.Nombre+d.p.tr(" más nuevo (")+linea(s.jhNuevo)+"; tienes "+linea(Version)+").", terminalid.Nombre+" actualizar --servidor "+citar(s.base))
	}
	if s.errAlm != nil {
		arreglo := arregloDePermisos(s.errAlm.Error())
		if arreglo == nil {
			arreglo = []string{entrar}
		}
		d.falla(salidaSesion, "sesion", s.base, s.errAlm.Error(), arreglo...)
		return
	}
	var guardada sesion
	var err error
	if p.fija != nil {
		guardada = *p.fija
		entrar = "export " + variableTokenArchivo + d.p.tr("=<archivo con un token que sirva>")
	} else {
		guardada, err = s.alm.leerPropia()
	}
	if errors.Is(err, errSinSesion) {
		d.falla(salidaSesion, "sesion", s.base, d.p.tr("No has entrado en ")+s.base+".", entrar)
		return
	} else if err != nil {
		arreglo := arregloDePermisos(err.Error())
		if arreglo == nil {
			arreglo = []string{entrar}
		}
		d.falla(salidaSesion, "sesion", s.base, err.Error(), arreglo...)
		return
	}
	if !s.llega {
		d.salta("sesion", s.base, d.p.tr("Tu sesión está guardada; no se comprobó porque no se llega al servidor."))
		return
	}
	if guardada.Clase == claseToken && p.fija == nil {
		entrar += " --con-token < archivo"
	}
	p.elegida = &s.alm
	datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil)
	var u cuenta
	if err == nil && (json.Unmarshal(datos, &u) != nil || u.Handle == "") {
		err = fallo(salidaServidor, ilegibleRespuesta+" ¿Es la dirección de un jighub?")
	}
	if err != nil {
		salida := salidaSesion
		var f *falla
		if errors.As(err, &f) {
			salida = f.salida
		}
		d.falla(salida, "sesion", s.base, d.p.tr("Tu sesión en ")+s.base+d.p.tr(" no sirve: ")+linea(err.Error()), entrar)
		return
	}
	s.sesion, s.agente = true, u.Kind == "agent"
	d.bien("sesion", s.base, d.p.tr("Entraste en ")+s.base+d.p.tr(" como @")+linea(u.Handle)+" ("+linea(u.Kind)+").")
	if t := u.Token; t != nil && !t.ExpiresAt.IsZero() && guardada.Clase == claseToken {
		if queda := t.ExpiresAt.Sub(p.e.Ahora()); queda < 7*24*time.Hour {
			d.aviso("token", s.base, d.p.tr("El token con el que entraste vence el ")+fecha(t.ExpiresAt)+".", entrar)
		}
	}
}

func (d *diagnostico) jigDelServidor(s *servidorMirado, j jigDeAqui) {
	p := d.p
	if j.sirve && s.instalador != nil && j.version != nil && slices.Compare(s.instalador, j.version) > 0 {
		d.aviso("jig-version", s.base, d.p.tr("Tu jig (")+textoDeJig(j.version)+d.p.tr(") es anterior al que reparte esta instalación (")+textoDeJig(s.instalador)+").",
			instalarJig([]*servidorMirado{s}, true)...)
	}
	if !s.sesion {
		d.salta("jig-sesion", s.base, d.p.tr("La sesión de jig no se comprobó: primero tiene que estar la de ")+terminalid.Nombre+".")
		return
	}
	p.elegida = &s.alm
	t, err := p.dondeRecibe()
	if err != nil {
		var f *falla
		if errors.As(err, &f) && f.salida == salidaRechazo {
			d.aviso("jig-red", s.base, s.base+d.p.tr(" no recibe jig por red (ni «")+terminalid.Nombre+d.p.tr(" subir» ni «jig clone»): lo abre quien administra la instalación."))
		} else {
			d.falla(salidaServidor, "jig-red", s.base, d.p.tr("No se pudo preguntar la dirección de jig: ")+linea(err.Error()))
		}
		return
	}
	s.topes = t
	if !j.sirve {
		d.salta("jig-sesion", s.base, d.p.tr("La sesión de jig no se comprobó: primero arregla jig."))
		return
	}
	entra := "jig login " + citar(t.Remoto)
	_, err = p.jigAlcanza(t.Remoto, proyectoSonda)
	if errors.Is(err, errSinJig) {
		d.salta("jig-sesion", s.base, d.p.tr("La sesión de jig no se comprobó: no se pudo arrancar jig."))
		return
	}
	if err != nil {
		msg := err.Error()
		bajo := strings.ToLower(msg)
		arreglo := []string{entra}
		if strings.Contains(bajo, "certificat") || strings.Contains(bajo, "certificad") || strings.Contains(bajo, "unknownissuer") {
			arreglo = []string{entra + " --ca autoridad.pem"}
		}
		// Un agente trabaja sin «jig login», con «jh jig»: no es un fallo, salvo que pregunte por una carpeta que quiere subir.
		if s.agente && t.JigAgente && motivoDeJig(err) == jigSinSesion && (len(p.args) == 0 || reProyecto.MatchString(p.args[0])) {
			d.aviso("jig-sesion", s.base, d.p.tr("jig no tiene sesión en ")+t.Remoto+d.p.tr(". Para trabajar no te hace falta: con tu token, «")+terminalid.Nombre+
				d.p.tr(" jig <org/proyecto> -- clone». La piden «")+terminalid.Nombre+d.p.tr(" subir», «")+terminalid.Nombre+d.p.tr(" bajar» y «jig clone»: «")+entra+d.p.tr("» (lo aprueba quien responde por ti)."))
			return
		}
		d.falla(salidaSesion, "jig-sesion", s.base, d.p.tr("jig no pudo hablar con ")+t.Remoto+": "+linea(msg), arreglo...)
		return
	}
	s.jig = true
	d.bien("jig-sesion", s.base, d.p.tr("jig tiene sesión en ")+t.Remoto+d.p.tr(". Si al crear un proyecto dice que el token no tiene el alcance, repite «")+entra+"».")
}

// fueraDeJig dice si la sesión de jig no llega a ese proyecto; si jig falla por otra cosa, no se afirma.
func (d *diagnostico) fueraDeJig(s *servidorMirado, proyecto string) bool {
	alcanza, err := d.p.jigAlcanza(s.topes.Remoto, proyecto)
	return !alcanza && err == nil
}

// organizaciones dice dónde se puede crear un proyecto y cuánto cupo queda.
func (d *diagnostico) organizaciones(s *servidorMirado) {
	p := d.p
	if !s.sesion {
		return
	}
	p.elegida = &s.alm
	datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil)
	var u cuenta
	if err != nil || json.Unmarshal(datos, &u) != nil {
		return
	}
	if len(u.Incomplete) > 0 {
		d.aviso("organizaciones", s.base, d.p.tr("No se pudieron leer tus organizaciones: vuelve a pasar el diagnóstico antes de dar ninguna por inexistente."))
		return
	}
	if sinVerOrganizaciones(u) {
		d.aviso("organizaciones", s.base, d.p.sinOrgRead(s.base))
		return
	}
	var si, no []string
	for i, o := range u.Orgs {
		if i == maxOrgsMiradas {
			d.salta("organizaciones", s.base, fmt.Sprintf(d.p.tr("Quedan %d organizaciones sin mirar: «%s que-puedo <organización>»."), len(u.Orgs)-i, terminalid.Nombre))
			break
		}
		m := orgMirada{Servidor: s.base, Org: o.Slug, Rol: o.Role}
		var x struct {
			Can []struct {
				Permission string `json:"permission"`
			} `json:"can"`
			Cannot []struct {
				Permission string `json:"permission"`
				How        string `json:"how"`
			} `json:"cannot"`
		}
		datos, err := p.api(http.MethodGet, "/api/v1/orgs/"+url.PathEscape(o.Slug)+"/what-can-i-do", nil, nil)
		if err == nil && json.Unmarshal(datos, &x) == nil {
			puede := false
			for _, a := range x.Can {
				puede = puede || a.Permission == "project.create"
			}
			m.Crear = &puede
			for _, a := range x.Cannot {
				if a.Permission == "project.create" {
					m.Porque = linea(a.How)
				}
			}
		} else if err != nil {
			m.Porque = linea(err.Error())
		}
		c := p.cupoDe(o.Slug)
		m.Proyectos, m.EspacioMB = c.ProyectosLibres, c.EspacioLibreMB
		d.inf.Orgs = append(d.inf.Orgs, m)
		switch {
		case m.Crear == nil:
			no = append(no, linea(o.Slug)+d.p.tr(" (no se pudo mirar)"))
		case !*m.Crear:
			no = append(no, linea(o.Slug)+" ("+m.Porque+")")
		default:
			texto := linea(o.Slug)
			var cupo []string
			if m.Proyectos != nil {
				cupo = append(cupo, fmt.Sprintf(d.p.tr("caben %d proyectos más"), *m.Proyectos))
			}
			if m.EspacioMB != nil {
				cupo = append(cupo, fmt.Sprintf(d.p.tr("quedan %d MiB"), *m.EspacioMB))
			}
			if len(cupo) > 0 {
				texto += " (" + strings.Join(cupo, ", ") + ")"
			}
			si = append(si, texto)
		}
		if m.Proyectos != nil && *m.Proyectos == 0 {
			d.aviso("cupo", s.base, d.enLa(o.Slug)+d.p.tr(" no cabe ningún proyecto más en su plan. Libera cupo o pide un plan mayor en ")+s.base+"/orgs/"+url.PathEscape(o.Slug)+"/facturacion")
		}
		if m.EspacioMB != nil && *m.EspacioMB == 0 {
			d.aviso("cupo", s.base, d.enLa(o.Slug)+d.p.tr(" no queda espacio en su plan. Libera espacio o pide un plan mayor en ")+s.base+"/orgs/"+url.PathEscape(o.Slug)+"/facturacion")
		}
	}
	switch {
	case len(si) > 0:
		msg := d.p.tr("Puedes crear proyectos en: ") + strings.Join(si, ", ") + "."
		if len(no) > 0 {
			msg += d.p.tr(" No en: ") + strings.Join(no, "; ") + "."
		}
		d.bien("organizaciones", s.base, msg)
	case len(no) > 0:
		d.aviso("organizaciones", s.base, d.p.tr("No puedes crear proyectos en ninguna organización: ")+strings.Join(no, "; ")+d.p.tr(". Para subir a uno que ya exista basta con poder entrar cambios en él."))
	case s.agente: // un agente no crea organizaciones ni recibe invitaciones: lo hace quien responde por él
		d.aviso("organizaciones", s.base, d.p.tr("No estás en ninguna organización: pídele a tu responsable que te dé acceso a una."))
	default:
		d.aviso("organizaciones", s.base, d.p.tr("No estás en ninguna organización. Crea una en ")+s.base+d.p.tr("/orgs o pide que te inviten."))
	}
	var altas struct {
		Quedan *int `json:"new_projects_left"`
	}
	if datos, err := p.api(http.MethodGet, "/api/v1/user/upload", nil, nil); err == nil && json.Unmarshal(datos, &altas) == nil && altas.Quedan != nil && *altas.Quedan == 0 {
		d.aviso("cupo", s.base, d.p.tr("Ya no te quedan altas de proyectos en las últimas 24 horas: espera para crear otro. Subir a los que ya existen sigue yendo."))
	}
}

// ---- el proyecto ----

// proyecto dice si quien pregunta puede leer y escribir en org/nombre, con lo mismo que «que-puedo».
func (d *diagnostico) proyecto(nombre string, servidores []*servidorMirado) {
	p := d.p
	repetir := terminalid.Nombre + " doctor " + nombre
	if len(servidores) != 1 {
		var arreglo []string
		for _, s := range servidores {
			arreglo = append(arreglo, repetir+" --servidor "+citar(s.base))
		}
		if arreglo == nil {
			d.salta("leer", "", d.p.tr("No se miró ")+nombre+": primero entra.")
			return
		}
		d.falla(salidaUso, "leer", "", d.p.tr("Tienes sesión en varios jighub: di en cuál mirar ")+nombre+".", arreglo...)
		return
	}
	s := servidores[0]
	if !s.sesion {
		d.salta("leer", s.base, d.p.tr("No se miró ")+nombre+d.p.tr(": arregla antes la sesión y repite."))
		return
	}
	p.elegida = &s.alm
	org, slug, _ := strings.Cut(nombre, "/")
	ruta := "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(slug)
	acceso := s.base + "/" + url.PathEscape(org) + "/" + url.PathEscape(slug) + "/ajustes/acceso"
	var x struct {
		Archived bool   `json:"archived"`
		Role     string `json:"role"`
		Can      []struct {
			Permission string `json:"permission"`
		} `json:"can"`
		Cannot []struct {
			Permission string `json:"permission"`
			Reason     string `json:"reason"`
			How        string `json:"how"`
			NeedsRole  string `json:"needs_role"`
		} `json:"cannot"`
	}
	datos, err := p.api(http.MethodGet, ruta+"/what-can-i-do", nil, nil)
	if err == nil && json.Unmarshal(datos, &x) != nil {
		err = fallo(salidaServidor, ilegibleRespuesta)
	}
	if err != nil {
		salida := salidaServidor
		var f *falla
		if errors.As(err, &f) {
			salida = f.salida
		}
		if salida == salidaNoExiste {
			d.falla(salida, "leer", s.base, d.p.tr("No puedes leer ")+nombre+d.p.tr(", o no existe («")+terminalid.Nombre+d.p.tr(" proyectos» enseña los que ves). En un proyecto privado no basta tu papel en la organización: hace falta uno en el proyecto. Pásale esta dirección a quien lo mantiene."), acceso)
			return
		}
		d.falla(salida, "leer", s.base, d.p.tr("No se pudo mirar ")+nombre+": "+linea(err.Error()), repetir)
		return
	}
	var ver struct {
		JigProject  string `json:"jig_project"`
		ReceiveOnly bool   `json:"receive_only"`
		URL         string `json:"url"`
	}
	if datos, err := p.api(http.MethodGet, ruta, nil, nil); err == nil && json.Unmarshal(datos, &ver) != nil {
		ver.JigProject = ""
	}
	var clonar []string
	enJig := reProyectoJig.MatchString(ver.JigProject)
	if enJig && s.topes.Remoto != "" {
		clonar = []string{ordenDeClonar(s.topes.Remoto, ver.JigProject)}
	}
	papel := d.p.tr("sin papel en el proyecto")
	if x.Role != "" {
		papel = d.p.tr("papel ") + d.p.enClaroRol(x.Role)
	}
	d.bien("leer", s.base, d.p.tr("Puedes leer ")+nombre+" ("+papel+").", clonar...)
	if enJig && s.jig && d.fueraDeJig(s, ver.JigProject) {
		d.aviso("alcance", s.base, d.p.tr("Tu sesión de jig no alcanza ")+ver.JigProject+d.p.tr(" (¿te dieron acceso después de entrar, o no lo marcaste al aprobar?)."),
			"jig login "+citar(s.topes.Remoto))
	}
	puede := map[string]bool{}
	for _, a := range x.Can {
		puede[a.Permission] = true
	}
	switch {
	case x.Archived:
		d.aviso("escribir", s.base, nombre+d.p.tr(" está archivado: es de solo lectura."))
		return
	case ver.ReceiveOnly:
		d.bien("escribir", s.base, nombre+" solo recibe. "+authz.ReceiveOnlyPhrase)
		return
	case puede["project.land"]:
		d.bien("escribir", s.base, d.p.tr("Puedes escribir (entrar cambios) en ")+nombre+".")
		return
	}
	porque, motivo, falta := "", "", ""
	for _, a := range x.Cannot {
		if a.Permission == "project.land" {
			porque, motivo, falta = linea(a.How), a.Reason, a.NeedsRole
		}
	}
	// La cuenta llega y es esta sesión de jh la que se aprobó sin ese permiso: jig va con la suya.
	if (motivo == "token_permission" || motivo == "token_scope") && falta == "" {
		d.aviso("escribir", s.base, d.p.tr("Tu cuenta puede escribir en ")+nombre+d.p.tr(", pero esta sesión de ")+terminalid.Nombre+d.p.tr(" no lleva el permiso. jig va con su propia sesión: al aprobar «jig login» tiene que ir marcado entrar cambios."),
			terminalid.Nombre+" entrar "+citar(s.base))
		return
	}
	msg := d.p.tr("No puedes escribir (entrar cambios) en ") + nombre + ": " + porque
	arreglo := []string{terminalid.Nombre + " que-puedo " + nombre}
	if motivo == "role" || falta != "" {
		if puede["project.comment"] {
			arreglo = []string{terminalid.Nombre + " proyecto pedir-acceso " + nombre + " contributor"}
		} else {
			arreglo = []string{acceso}
		}
	}
	if puede["project.propose"] {
		d.aviso("escribir", s.base, msg+d.p.tr(" Sí puedes proponer cambios."), arreglo...)
		return
	}
	d.falla(salidaPermiso, "escribir", s.base, msg, arreglo...)
}

// ---- la carpeta ----

// ordenesDelMensaje son las órdenes que un mensaje de «subir» trae en líneas sangradas, o los pasos que da en su JSON.
func ordenesDelMensaje(err error) []string {
	var f *falla
	if errors.As(err, &f) && f.json != nil {
		var x struct {
			Error struct {
				Details struct {
					Steps []string `json:"steps"`
				} `json:"details"`
			} `json:"error"`
		}
		if json.Unmarshal(f.json, &x) == nil && len(x.Error.Details.Steps) > 0 {
			return x.Error.Details.Steps
		}
	}
	var out []string
	for l := range strings.Lines(err.Error()) {
		if t := strings.TrimSpace(l); strings.HasPrefix(l, "  ") && reOrdenDeAviso.MatchString(t) {
			out = append(out, t)
		}
	}
	if out != nil {
		return out
	}
	for _, m := range reOrdenEnFrase.FindAllStringSubmatch(err.Error(), -1) {
		if o := m[1] + m[2] + m[3]; !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

func (d *diagnostico) carpeta(carpeta string, servidores []*servidorMirado) {
	p := d.p
	x := citar(carpeta)
	d.inf.Carpeta = &carpetaMirada{Ruta: carpeta}
	dir, err := p.enDisco(carpeta)
	if err != nil {
		d.falla(salidaOtro, "carpeta", "", err.Error())
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		d.falla(salidaUso, "carpeta", "", "«"+linea(carpeta)+d.p.tr("» no es una carpeta."))
		return
	}
	// Lo mismo que mira «jh subir»: en la misma carpeta, jig gana a git.
	if hay := p.mirarCarpeta(dir); hay.clase == hayJig {
		d.inf.Carpeta.Estado = "jig"
		es := d.p.tr("Va con jig (gana a git, si también lo tiene): sus cambios entran desde una carpeta de «jig start».")
		if hay.trabajo {
			es = d.p.tr("Es una carpeta de trabajo de jig: lo que hagas en ella entra con «jig land \"por qué\"», no con git.")
		}
		d.bien("carpeta", "", es+d.p.tr(" Para llevarlo a jighub: «")+terminalid.Nombre+" subir "+x+"».")
		return
	}
	repo, err := abrirRepo(p.ctx, dir, p.valores["rama"])
	if err != nil {
		d.falla(salidaOtro, "carpeta", "", err.Error(), ordenesDelMensaje(err)...)
		return
	}
	if len(servidores) != 1 {
		var arreglo []string
		for _, s := range servidores {
			arreglo = append(arreglo, terminalid.Nombre+" doctor "+x+" --servidor "+citar(s.base))
		}
		if arreglo == nil {
			d.salta("carpeta", "", d.p.tr("Es un repositorio de git (rama ")+linea(repo.rama)+d.p.tr("). Frente a jighub no se miró: primero entra."))
			return
		}
		d.falla(salidaUso, "carpeta", "", d.p.tr("Tienes sesión en varios jighub: di con cuál mirar la carpeta."), arreglo...)
		return
	}
	s := servidores[0]
	if !s.sesion || !s.jig {
		d.salta("carpeta", s.base, d.p.tr("Es un repositorio de git (rama ")+linea(repo.rama)+d.p.tr("). Frente al proyecto no se miró: arregla antes lo de arriba y repite."))
		return
	}
	p.elegida = &s.alm
	org, nombre, _, err := p.destinoDe(repo, s.topes)
	if err != nil {
		d.falla(salidaUso, "carpeta", s.base, err.Error(), terminalid.Nombre+" doctor "+x+" --dueno ORGANIZACION --nombre NOMBRE")
		return
	}
	d.inf.Carpeta.Org, d.inf.Carpeta.Nombre = org, nombre
	destino := x
	for _, o := range []string{"dueno", "nombre", "rama"} {
		if v := p.valores[o]; v != "" {
			destino += " --" + o + " " + citar(v)
		}
	}

	// «jh subir» solo para mirar: hace todas sus comprobaciones y se para antes de crear o subir.
	var buf bytes.Buffer
	e := *p.e
	e.Salida = &buf
	una := *p
	una.e, una.out, una.soloRevisar = &e, &buf, true
	una.args, una.marcas = []string{dir}, map[string]bool{"json": true}
	una.valores = map[string]string{}
	for _, o := range []string{"dueno", "nombre", "rama", "servidor"} {
		if v, ok := p.valores[o]; ok {
			una.valores[o] = v
		}
	}
	if err := una.subirRepo(); err != nil {
		salida, arreglo := salidaRechazo, ordenesDelMensaje(err)
		var f *falla
		if errors.As(err, &f) {
			salida = f.salida
		}
		if m := reOtraVisibilidad.FindStringSubmatch(err.Error()); m != nil && arreglo == nil {
			arreglo = []string{terminalid.Nombre + " subir " + destino + " --visibilidad " + m[1]}
		}
		d.falla(salida, "carpeta", s.base, err.Error(), arreglo...)
		return
	}
	var v struct {
		Estado   string          `json:"state"`
		Proyecto *proyectoSubido `json:"project"`
		Pasos    []string        `json:"steps"`
		Avisos   []string        `json:"warnings"`
	}
	if json.Unmarshal(buf.Bytes(), &v) != nil {
		d.falla(salidaOtro, "carpeta", s.base, d.p.tr("No se entendió el estado del repositorio."), terminalid.Nombre+" subir "+destino+" --estado")
		return
	}
	d.inf.Carpeta.Estado, d.inf.Carpeta.Proyecto = v.Estado, v.Proyecto
	donde := linea(org + "/" + nombre)
	subir := terminalid.Nombre + " subir " + destino
	switch v.Estado {
	case loteCrear:
		crear := slices.IndexFunc(d.inf.Orgs, func(m orgMirada) bool { return m.Servidor == s.base && strings.EqualFold(m.Org, org) })
		switch {
		case crear >= 0 && d.inf.Orgs[crear].Crear != nil && !*d.inf.Orgs[crear].Crear:
			d.falla(salidaPermiso, "carpeta", s.base, donde+d.p.tr(" no existe y no puedes crear proyectos en ")+linea(org)+": "+d.inf.Orgs[crear].Porque,
				terminalid.Nombre+" subir "+x+" --dueno OTRA-ORGANIZACION")
		case crear >= 0 && d.inf.Orgs[crear].Proyectos != nil && *d.inf.Orgs[crear].Proyectos == 0:
			d.falla(salidaRechazo, "carpeta", s.base, donde+d.p.tr(" no existe y en ")+linea(org)+d.p.tr(" no cabe ningún proyecto más."),
				terminalid.Nombre+" subir "+x+" --dueno OTRA-ORGANIZACION")
		case crear < 0 && len(d.inf.Orgs) > 0 && len(d.inf.Orgs) < maxOrgsMiradas:
			d.aviso("carpeta", s.base, d.p.tr("Se crearía ")+donde+d.p.tr(", pero no estás en la organización ")+linea(org)+d.p.tr(" (o tu token no la ve)."),
				terminalid.Nombre+" subir "+x+" --dueno OTRA-ORGANIZACION")
		case crear < 0 || d.inf.Orgs[crear].Crear == nil:
			d.aviso("carpeta", s.base, d.p.tr("Todavía no está en jighub: se crearía ")+donde+d.p.tr(" con la rama ")+linea(repo.rama)+
				d.p.tr(" y cabe, pero no se comprobó que puedas crear proyectos en ")+linea(org)+".", subir)
		default:
			d.bien("carpeta", s.base, d.p.tr("Todavía no está en jighub: se crearía ")+donde+d.p.tr(" con la rama ")+linea(repo.rama)+" y todo cabe.", subir)
		}
	case loteSubir, estadoPorSubir, estadoSinSubir:
		d.bien("carpeta", s.base, donde+d.p.tr(": hay cosas por subir y todo cabe."), subir)
	case estadoJigAvanzo:
		d.aviso("carpeta", s.base, donde+d.p.tr(": jighub tiene cambios que tu copia no."), v.Pasos...)
	default:
		d.bien("carpeta", s.base, donde+d.p.tr(": al día, no hay nada que subir ni que bajar."))
	}
	if y := v.Proyecto; y != nil && reProyectoJig.MatchString(y.JigProject) {
		if s.jig && d.fueraDeJig(s, y.JigProject) {
			d.aviso("alcance", s.base, d.p.tr("Tu sesión de jig no alcanza ")+y.JigProject+d.p.tr(" (¿se creó después de entrar, o no lo marcaste al aprobar?)."),
				"jig login "+citar(s.topes.Remoto))
		}
		if y.JigProject != y.Org+"."+y.Slug {
			d.bien("nombre-en-jig", s.base, d.p.tr("En jig ese proyecto se llama ")+y.JigProject+d.p.tr(" (en --project va ese nombre, tal cual)."),
				ordenDeClonar(s.topes.Remoto, y.JigProject))
		}
	}
	for _, a := range v.Avisos {
		d.aviso("repositorio", s.base, limpiar(a))
	}
}

// ---- lo que se dice ----

func (d *diagnostico) informar() error {
	p := d.p
	salida := salidaBien
	for _, c := range d.inf.Cosas {
		switch c.Estado {
		case diagFalla:
			d.inf.Fallas++
			if salida == salidaBien {
				salida = c.salida
			}
		case diagAviso:
			d.inf.Avisos++
		}
	}
	d.inf.Bien = d.inf.Fallas == 0
	if p.json() {
		crudo, err := json.Marshal(d.inf)
		if err != nil {
			return err
		}
		if err := escribeJSON(p.e.Salida, p.ocultos, crudo); err != nil {
			return err
		}
	} else {
		marcas := map[string]string{diagBien: "bien ", diagAviso: "aviso", diagFalla: "FALLA", diagNada: "  -  "}
		for _, c := range d.inf.Cosas {
			texto := d.p.tr(marcas[c.Estado]) + "  " + linea(c.Mensaje)
			if len(c.Arreglo) > 0 {
				titulo := d.p.tr("  Arréglalo: ")
				if c.Estado == diagBien {
					titulo = d.p.tr("  Sigue: ")
				}
				// « ; » deja la línea pegable tal cual en el intérprete.
				texto += titulo + linea(strings.Join(c.Arreglo, " ; "))
			}
			p.di("%s", texto)
		}
		p.di("")
		switch {
		case d.inf.Fallas > 0:
			p.di("Fallos: %d; avisos: %d. Empieza por el primer FALLA y repite «%s doctor».", d.inf.Fallas, d.inf.Avisos, terminalid.Nombre)
		case d.inf.Avisos > 0:
			p.di("Sin fallos; avisos: %d.", d.inf.Avisos)
		default:
			p.di("Todo bien.")
		}
	}
	if salida != salidaBien {
		return fallo(salida, "Hay cosas que arreglar: cada una lleva arriba su orden.")
	}
	return nil
}
