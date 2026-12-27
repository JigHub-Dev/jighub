package terminal

// `jh jig <org/proyecto> -- <orden de jig>`: un agente en un servidor o en CI usa jig solo con su token. El token largo se
// canjea en /oauth/token por uno de minutos para jigd (el mismo canje de «subir --ci»), limitado a ese proyecto y ligado a una
// clave de esta máquina (DPoP). jig lo lee de JIG_TOKEN_FILE; el token largo no le llega. A diferencia de «subir --ci», la
// carpeta de jig se queda: en ella viven el clon y las carpetas de trabajo.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

var variableCarpetaJig = strings.ToUpper(terminalid.Nombre) + "_JIG_HOME"

func (p *peticion) jigDeAgente() error {
	org, nombre, _ := strings.Cut(p.args[0], "/")
	orden := p.args[1:]
	if !reProyecto.MatchString(p.args[0]) || len(orden) == 0 {
		return uso("Uso: " + terminalid.Nombre + " jig <org/proyecto> -- <orden de jig...>")
	}
	s, err := p.sesionGuardadaODelEntorno()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(s.Token, "jh_agt_") {
		return fallo(salidaSesion, "«"+terminalid.Nombre+" jig» es para el token de un agente (jh_agt_). Una persona usa «jig login».")
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	if !reRemotoJig.MatchString(t.Remoto) {
		return fallo(salidaServidor, "Esta instalación no atiende jig desde otra máquina: pídeselo a tu responsable. Mientras tanto, «"+
			terminalid.Nombre+" escribir» y las propuestas funcionan con tu token.")
	}
	if !t.JigAgente {
		return fallo(salidaServidor, "«"+terminalid.Nombre+" jig» está apagado en esta instalación: su jig no corta al momento lo ya firmado (hace falta jigd principal @304 o posterior). "+
			"Pídeselo a tu responsable. Mientras, «"+terminalid.Nombre+" escribir» y las propuestas funcionan con tu token.")
	}
	ya, err := p.buscarProyecto(org, nombre)
	if err != nil {
		return err
	}
	if ya == nil {
		return fallo(salidaNoExiste, linea(p.args[0])+" no existe o tu token no lo ve. Mira «"+terminalid.Nombre+" proyectos»; si falta, pídeselo a tu responsable.")
	}
	if !reProyectoJig.MatchString(ya.JigProject) {
		return fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
	}

	hogar, err := p.hogarDeAgente(org, nombre)
	if err != nil {
		return err
	}
	// Donde jig busca la clave de un servidor: <JIG_HOME>/remotes/<servidor>/dpop.key.
	claves := filepath.Join(hogar, "remotes", strings.TrimPrefix(t.Remoto, "https://"))
	if err := os.MkdirAll(claves, 0o700); err != nil {
		return fallo(salidaOtro, "No se pudo crear "+claves+".")
	}
	clave, err := claveGuardada(filepath.Join(claves, "dpop.key"))
	if err != nil {
		return err
	}

	// Cómo se propone sin poder entrar cambios: es lo que hay que hacer después.
	proponer := p.tr("Lo que cambies en la carpeta se propone con «") + terminalid.Nombre + " propuesta abrir " + p.args[0] + " --titulo T --carpeta .»."
	sinSesion := false
	leer := "project:" + ya.JigProject + ":read"
	c := canje{transporte: p.e.Transporte, ahora: p.e.Ahora, base: s.Servidor, largo: s.Token, alcance: leer + " project:" + ya.JigProject + ":land", clave: clave}
	tok, r, err := c.pide(p.ctx)
	if err == nil && tok.Error == "invalid_target" { // con varios jigd hay que decir cuál
		c.audiencia = t.Remoto
		tok, r, err = c.pide(p.ctx)
	}
	if err == nil && tok.Error == "invalid_scope" { // puede leer y no entrar: se sigue leyendo, y se dice por qué
		porQue := linea(tok.Description)
		c.alcance = leer
		tok, r, err = c.pide(p.ctx)
		if err == nil && tokenSirve(tok, r) {
			fmt.Fprintln(p.err, "Solo lectura: "+porQue+". "+proponer)
		}
	}
	if err != nil {
		return err
	}
	// De un proyecto público solo lleva alcance quien tiene un rol en él: lo demás lo lee sin sesión, también jig.
	if !tokenSirve(tok, r) && tok.Error == "invalid_scope" && ya.Visibility == "public" {
		if orden[0] == "land" {
			return fallo(salidaPermiso, "Sin un rol en este proyecto no entras cambios. "+proponer)
		}
		sinSesion = true
		fmt.Fprintln(p.err, p.tr("No tienes un rol en este proyecto público: jig va sin sesión, solo para leer. ")+proponer)
	} else if !tokenSirve(tok, r) {
		switch tok.Error {
		case "invalid_grant":
			return fallo(salidaSesion, linea(tok.Description)+". Pídele a tu responsable que lo mire: no sirve reintentar.")
		case "invalid_scope":
			return fallo(salidaPermiso, "Tu token no puede leer este proyecto: "+linea(tok.Description)+
				"\nPídele a tu responsable un rol en el proyecto y los permisos project.read y, para entrar cambios, project.land.")
		}
		return errorDeCanje(r, tok)
	}
	var archivo string
	if !sinSesion {
		p.ocultos.anota(tok.Access)
		// Siempre la misma ruta: el jigd local del clon la recibe al arrancar y la relee en cada petición.
		archivo = filepath.Join(hogar, "token")
		if err := reemplazar(archivo, strings.NewReader(tok.Access), 0o600); err != nil {
			return fallo(salidaOtro, "No se pudo escribir en "+hogar+".")
		}
		parar := p.renovarCanje(c, archivo, tok)
		defer parar()
	}

	if len(orden) == 1 && orden[0] == "clone" {
		orden = []string{"clone", t.Remoto + "/" + ya.JigProject}
	}
	// Sin «--project» y fuera de una carpeta, jig pide la lista de proyectos para adivinarlo, y el proxy no la publica.
	if orden[0] != "clone" && !slices.Contains(orden, "--project") {
		orden = append([]string{"--project", ya.JigProject}, orden...)
	}
	bin, err := rutaDeJig(p.e.Var)
	if err != nil {
		return fallo(salidaOtro, "No está jig en esta máquina. Instálalo («"+terminalid.Nombre+" doctor» dice cómo) o pídeselo a tu responsable.")
	}
	volver := ponerEnEntorno(map[string]string{"JIG_HOME": hogar, "JIG_TOKEN_FILE": archivo, "JIG_REMOTE": t.Remoto})
	defer volver()
	cmd := exec.CommandContext(p.ctx, bin, orden...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = p.e.Dir, p.e.Entrada, p.out, p.err
	err = cmd.Run()
	var salio *exec.ExitError
	if errors.As(err, &salio) {
		if sinSesion && (orden[0] == "clone" || slices.Contains(orden, "start")) {
			fmt.Fprintln(p.err, p.tr("Si jig pide entrar, esta instalación no deja clonar sin un rol: cambia archivos con «")+terminalid.Nombre+p.tr(" archivo cambiar» o «")+
				terminalid.Nombre+p.tr(" escribir», que quedan como propuesta («")+terminalid.Nombre+" contribuir "+p.args[0]+"»).")
		}
		// Sale con el código de jig (3 choque, 5 reintentar, 7 nada que entrar): el agente decide por él. Con --json el «code»
		// es «jig», porque esos números no son los de jh.
		f := fallo(salidaOtro, fmt.Sprintf("jig salió con código %d: su mensaje está arriba.", salio.ExitCode()))
		if c := salio.ExitCode(); c > 0 {
			f.salida = c
		}
		f.json, _ = json.Marshal(map[string]any{"error": map[string]any{"code": "jig", "message": f.msg}})
		return f
	}
	if err != nil {
		return fallo(salidaOtro, "No se pudo arrancar jig.")
	}
	// Tras «clone» y «start» jig enseña cómo seguir con «jig …» a secas, que sin «jig login» no entra.
	if p.args[1] == "clone" || p.args[1] == "start" {
		jh := terminalid.Nombre + " jig " + p.args[0] + " -- "
		despues := jh + p.tr("land \"por qué\".")
		if sinSesion {
			despues = "«" + terminalid.Nombre + " propuesta abrir " + p.args[0] + " --titulo T --carpeta .»."
		}
		fmt.Fprintln(p.err, p.tr("Con tu token sigue por aquí («jig» a secas pide «jig login»): ")+jh+p.tr("start \"tarea\", y dentro de la carpeta que dé, ")+despues)
	}
	return nil
}

// hogarDeAgente es el JIG_HOME de ese proyecto. Nunca el ~/.jig de la persona: allí está su «jig login» y su dpop.key.
func (p *peticion) hogarDeAgente(org, nombre string) (string, error) {
	casa := p.e.Var("HOME")
	base := p.e.Var(variableCarpetaJig)
	if base == "" {
		if casa == "" {
			return "", fallo(salidaOtro, "No se sabe dónde guardar lo de jig: define "+variableCarpetaJig+".")
		}
		base = filepath.Join(casa, "."+terminalid.Nombre+"-jig")
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return "", fallo(salidaOtro, "No se entiende "+variableCarpetaJig+".")
	}
	if casa != "" {
		suya := filepath.Join(casa, ".jig")
		if cuelgaDe(filepath.Join(base, org, nombre), suya) {
			return "", uso(variableCarpetaJig + " no puede estar dentro de " + suya + ": es el jig de la persona.")
		}
	}
	return filepath.Join(base, org, nombre), nil
}

// cuelgaDe dice si ruta cae en carpeta o debajo, también a través de un enlace o escrita con otras mayúsculas.
func cuelgaDe(ruta, carpeta string) bool {
	if ruta == carpeta || strings.HasPrefix(ruta, carpeta+string(filepath.Separator)) {
		return true
	}
	suya, err := os.Stat(carpeta)
	if err != nil {
		return false
	}
	// De lo que aún no existe se mira lo último que sí, ya sin enlaces.
	for {
		if sin, err := filepath.EvalSymlinks(ruta); err == nil {
			ruta = sin
			break
		}
		if filepath.Dir(ruta) == ruta {
			return false
		}
		ruta = filepath.Dir(ruta)
	}
	for {
		if f, err := os.Stat(ruta); err == nil && os.SameFile(f, suya) {
			return true
		}
		if filepath.Dir(ruta) == ruta {
			return false
		}
		ruta = filepath.Dir(ruta)
	}
}

// claveGuardada es la clave DPoP de ese proyecto en esta máquina; la crea la primera vez. Sola no vale para nada: hace falta un
// token ligado a ella.
func claveGuardada(ruta string) (ed25519.PrivateKey, error) {
	rota := fallo(salidaOtro, ruta+" no es la clave que escribió "+terminalid.Nombre+": bórrala y repite.")
	raw, err := os.ReadFile(ruta)
	if errors.Is(err, fs.ErrNotExist) {
		_, clave, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fallo(salidaOtro, "No hay de dónde sacar azar para la clave.")
		}
		if err := reemplazar(ruta, bytes.NewReader(claveParaJig(clave)), 0o600); err != nil {
			return nil, fallo(salidaOtro, "No se pudo escribir "+ruta+".")
		}
		return clave, nil
	}
	const cabecera = 16 // lo que va antes de la semilla en claveParaJig
	if err != nil || len(raw) < cabecera+ed25519.SeedSize {
		return nil, rota
	}
	clave := ed25519.NewKeyFromSeed(raw[cabecera : cabecera+ed25519.SeedSize])
	if !bytes.Equal(claveParaJig(clave), raw) {
		return nil, rota
	}
	return clave, nil
}
