package terminal

// `jh gancho instalar|quitar [carpeta]`: un gancho de git que, tras tu «git push», manda lo mismo a jighub con «jh subir».
// git no tiene un gancho de «después del push», así que es un pre-push que deja el trabajo en segundo plano y termina al
// momento: no frena el push ni lo puede hacer fallar. Lo de detrás («gancho correr») espera a ver la rama en el remoto y solo
// entonces sube, para no mandar lo que git rechazó. Lo que diga queda en <carpeta de git>/jighub/gancho.log. No pisa un
// gancho que ya esté, no crea proyectos y usa la sesión guardada de la persona.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const (
	marcaGancho    = "# jh-gancho "
	registroGancho = "gancho.log"
	falloGancho    = "gancho.fallo"

	esperaDelPush = 10 * time.Minute
	pasoDelPush   = 2 * time.Second
)

// sitioGancho es dónde está el repositorio y su pre-push.
type sitioGancho struct {
	repo   repoLocal // solo raiz y comun
	gancho string
	ajeno  string // core.hooksPath, si el repositorio lo usa
}

func (p *peticion) sitioDelGancho(carpeta string) (sitioGancho, error) {
	var s sitioGancho
	abs, err := filepath.Abs(carpeta)
	if err != nil {
		return s, uso("«" + linea(carpeta) + "» no es una carpeta.")
	}
	s.repo.raiz = abs
	if top, err := salidaGit(p.ctx, abs, "rev-parse", "--show-toplevel"); err == nil && top != "" {
		s.repo.raiz = top
	}
	comun, err := salidaGit(p.ctx, s.repo.raiz, "rev-parse", "--git-common-dir")
	if err != nil {
		return s, noEsRepo(abs, citar(carpeta), "", err)
	}
	absoluta := func(ruta string) string { // git las da relativas a la carpeta en la que se pregunta
		if filepath.IsAbs(ruta) {
			return filepath.Clean(ruta)
		}
		return filepath.Join(s.repo.raiz, ruta)
	}
	s.repo.comun = absoluta(comun)
	gancho, err := salidaGit(p.ctx, s.repo.raiz, "rev-parse", "--git-path", "hooks/pre-push")
	if err != nil {
		return s, fallo(salidaOtro, "No se pudo leer el repositorio.")
	}
	s.gancho = absoluta(gancho)
	s.ajeno, _ = salidaGit(p.ctx, s.repo.raiz, "config", "--get", "core.hooksPath")
	return s, nil
}

// lineaDelGancho es lo que arranca la subida, para quien ya tiene un pre-push suyo. No toca su entrada.
func lineaDelGancho(servidor string) string {
	return terminalid.Nombre + ` gancho correr "$1" . --servidor ` + citar(servidor) + ` </dev/null >/dev/null 2>&1 &`
}

func sumaDeGancho(cuerpo string) string {
	s := sha256.Sum256([]byte(cuerpo))
	return hex.EncodeToString(s[:8])
}

// guionDelGancho es el pre-push entero. La segunda línea lleva la suma del resto: así se sabe si sigue como se escribió.
func guionDelGancho(programa, servidor string) string {
	nombre := terminalid.Nombre
	cuerpo := "# Tras «git push», manda lo mismo a jighub con «" + nombre + " subir», en segundo plano. Se quita con «" + nombre + " gancho quitar».\n" +
		"programa=" + citar(programa) + "\n" +
		"[ -x \"$programa\" ] || programa=$(command -v " + nombre + ") || exit 0\n" +
		"umask 077\n" +
		"datos=$(git rev-parse --git-common-dir 2>/dev/null)/jighub\n" +
		"mkdir -p \"$datos\" 2>/dev/null || exit 0\n" +
		"[ -f \"$datos/" + falloGancho + "\" ] && echo \"" + nombre + ": la última subida a jighub falló; mira $datos/" + registroGancho + "\" >&2\n" +
		"remoto=$1\n" +
		"unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_PREFIX\n" +
		"(trap '' HUP; exec \"$programa\" gancho correr \"$remoto\" . --servidor " + citar(servidor) + ") </dev/null >\"$datos/" + registroGancho + "\" 2>&1 &\n" +
		"exit 0\n"
	return "#!/bin/sh\n" + marcaGancho + sumaDeGancho(cuerpo) + "\n" + cuerpo
}

// estadoDelGancho dice qué hay en el pre-push: nada, el nuestro sin tocar, el nuestro cambiado u otro.
func estadoDelGancho(ruta string) (string, error) {
	info, err := os.Lstat(ruta)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fallo(salidaOtro, "No se pudo mirar "+linea(ruta)+".")
	}
	if !info.Mode().IsRegular() {
		return "otro", nil
	}
	raw, err := os.ReadFile(ruta)
	if err != nil {
		return "", fallo(salidaOtro, "No se pudo leer "+linea(ruta)+".")
	}
	_, resto, _ := strings.Cut(string(raw), "\n")
	segunda, cuerpo, _ := strings.Cut(resto, "\n")
	suma, nuestro := strings.CutPrefix(segunda, marcaGancho)
	switch {
	case !nuestro:
		return "otro", nil
	case suma != sumaDeGancho(cuerpo):
		return "cambiado", nil
	}
	return "nuestro", nil
}

func carpetaDelArgumento(args []string, i int) string {
	if len(args) > i {
		return args[i]
	}
	return "."
}

func (p *peticion) ganchoInstalar() error {
	carpeta := carpetaDelArgumento(p.args, 0)
	s, err := p.sitioDelGancho(carpeta)
	if err != nil {
		return err
	}
	if p.mirarCarpeta(s.repo.raiz).clase == hayJig {
		return uso("Esta carpeta va con jig, que gana a git: el gancho de git no sirve aquí. Sube con: " + terminalid.Nombre + " subir " + citar(carpeta))
	}
	// Solo para un repositorio que ya se subió: un «git push» no crea proyectos.
	primero := fallo(salidaNoExiste, "Este repositorio todavía no se ha subido a este jighub. Primero:\n  "+terminalid.Nombre+" subir "+citar(carpeta))
	recuerdos := leerRecuerdos(s.repo)
	if len(recuerdos) == 0 {
		return primero
	}
	ses, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	rec := recuerdos[t.Remoto]
	if rec.Org == "" || rec.Rama == "" {
		return primero
	}
	aMano := p.tr("Para hacerlo a mano, añade esta línea a tu pre-push:\n  ") + lineaDelGancho(ses.Servidor)
	if s.ajeno != "" {
		return fallo(salidaChoque, "Este repositorio usa core.hooksPath ("+linea(s.ajeno)+"): sus ganchos no se tocan.\n"+aMano)
	}
	estado, err := estadoDelGancho(s.gancho)
	if err != nil {
		return err
	}
	if estado == "otro" || estado == "cambiado" {
		return fallo(salidaChoque, "Ya hay un pre-push en "+linea(s.gancho)+" y no se pisa.\n"+aMano)
	}
	programa := p.e.Programa
	if programa == "" {
		if programa, err = os.Executable(); err != nil {
			return fallo(salidaOtro, "No se sabe dónde está "+terminalid.Nombre+".")
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.gancho), 0o755); err != nil {
		return fallo(salidaOtro, "No se pudo crear "+linea(filepath.Dir(s.gancho))+".")
	}
	if err := reemplazar(s.gancho, strings.NewReader(guionDelGancho(programa, ses.Servidor)), 0o755); err != nil {
		return fallo(salidaOtro, "No se pudo escribir "+linea(s.gancho)+".")
	}
	p.di("Listo. Tras cada «git push», la rama %s se sube a %s/%s en segundo plano, con tu sesión.", linea(rec.Rama), linea(rec.Org), linea(rec.Nombre))
	p.di("Lo que pase queda en %s. Para quitarlo: %s gancho quitar", linea(filepath.Join(s.repo.comun, "jighub", registroGancho)), terminalid.Nombre)
	return nil
}

func (p *peticion) ganchoQuitar() error {
	s, err := p.sitioDelGancho(carpetaDelArgumento(p.args, 0))
	if err != nil {
		return err
	}
	estado, err := estadoDelGancho(s.gancho)
	if err != nil {
		return err
	}
	switch estado {
	case "":
		p.di("No había ningún gancho que quitar.")
		return nil
	case "otro":
		return fallo(salidaChoque, "El pre-push de "+linea(s.gancho)+" no lo puso "+terminalid.Nombre+": no se toca. Si añadiste la línea de «gancho correr», bórrala a mano.")
	case "cambiado":
		return fallo(salidaChoque, "El pre-push de "+linea(s.gancho)+" cambió desde que se instaló: no se borra. Quita a mano la línea de «gancho correr».")
	}
	if err := os.Remove(s.gancho); err != nil {
		return fallo(salidaOtro, "No se pudo borrar "+linea(s.gancho)+".")
	}
	_ = os.Remove(filepath.Join(s.repo.comun, "jighub", falloGancho))
	p.di("Gancho quitado.")
	return nil
}

// enElRemoto dice si ese remoto ya tiene la confirmación, según la copia local de sus ramas (git la mueve al acabar el push).
func enElRemoto(ctx context.Context, raiz, remoto, sha string) bool {
	refs, err := salidaGit(ctx, raiz, "for-each-ref", "--count=1", "--contains="+sha, "--format=%(refname)", "refs/remotes/"+remoto+"/")
	return err == nil && refs != ""
}

// ganchoCorrer es lo que arranca el gancho. Si sale mal deja la marca que el siguiente push enseña.
func (p *peticion) ganchoCorrer() error {
	remoto := p.args[0]
	s, err := p.sitioDelGancho(carpetaDelArgumento(p.args, 1))
	if err != nil {
		return err
	}
	marca := filepath.Join(s.repo.comun, "jighub", falloGancho)
	subido, err := p.subeTrasElPush(s, remoto)
	switch {
	case err != nil:
		_ = os.MkdirAll(filepath.Dir(marca), 0o700)
		_ = os.WriteFile(marca, nil, 0o600)
	case subido:
		_ = os.Remove(marca)
	}
	return err
}

// subeTrasElPush espera a que la rama que se subió la última vez esté en el remoto y la manda a jighub. subido es falso, sin
// error, si no había forma de saber que el push llegó.
func (p *peticion) subeTrasElPush(s sitioGancho, remoto string) (subido bool, err error) {
	raiz := s.repo.raiz
	if p.mirarCarpeta(raiz).clase == hayJig {
		p.di("Esta carpeta va con jig, que gana a git: el push de git no sube nada. Sube con: %s subir .", terminalid.Nombre)
		return false, nil
	}
	if _, errURL := salidaGit(p.ctx, raiz, "config", "--get", "remote."+remoto+".url"); errURL != nil {
		p.di("El push no fue a un remoto con nombre, así que no se sabe si llegó. Sube con: %s subir .", terminalid.Nombre)
		return false, nil
	}
	sinSubir := fallo(salidaNoExiste, "Este repositorio no se ha subido a este jighub. Primero: "+terminalid.Nombre+" subir .")
	recuerdos := leerRecuerdos(s.repo)
	if len(recuerdos) == 0 {
		return false, sinSubir
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return false, err
	}
	rec := recuerdos[t.Remoto]
	if rec.Org == "" || rec.Rama == "" {
		return false, sinSubir
	}
	limite := p.e.Ahora().Add(esperaDelPush)
	for {
		sha, err := salidaGit(p.ctx, raiz, "rev-parse", "--verify", "--quiet", "refs/heads/"+rec.Rama+"^{commit}")
		if err != nil || sha == "" {
			return false, fallo(salidaNoExiste, "La rama "+linea(rec.Rama)+", que es la que se sube a jighub, ya no está.")
		}
		if enElRemoto(p.ctx, raiz, remoto, sha) {
			break
		}
		if !p.e.Ahora().Before(limite) {
			p.di("La rama %s no llegó a %s (el push falló, o era de otra rama): no se sube nada.", linea(rec.Rama), linea(remoto))
			return false, nil
		}
		if err := p.e.Dormir(p.ctx, pasoDelPush); err != nil {
			return false, err
		}
	}
	// Dos pushes seguidos no suben a la vez: el segundo espera y suele encontrar que ya está.
	if soltar, err := (almacen{filepath.Join(s.repo.comun, "jighub")}).cerrojo(); err == nil {
		defer soltar()
	}
	p.args = []string{raiz}
	p.valores["rama"] = rec.Rama
	p.sinCrear = true
	if err := p.subirRepo(); err != nil {
		return false, err
	}
	return true, nil
}
