package terminal

// `jh bajar <carpeta>`: baja el proyecto a una carpeta de jig («jig clone») o pone al día la que ya lo es («jig sync»). No
// usa git; quien trabaja con git lo pide con --git (bajar_repo.go).

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"jighub/internal/authz"
)

func (p *peticion) bajar() error {
	if p.marcas["git"] {
		return p.bajarRepo()
	}
	dir := p.args[0]
	if !filepath.IsAbs(dir) {
		base := p.e.Dir
		if base == "" {
			var err error
			if base, err = os.Getwd(); err != nil {
				return fallo(salidaOtro, "No se sabe en qué carpeta estás.")
			}
		}
		dir = filepath.Join(base, dir)
	}
	dir = filepath.Clean(dir)
	x := citar(p.args[0])

	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return p.clonarProyecto(dir)
	} else if err != nil {
		return fallo(salidaOtro, "No se pudo mirar «"+linea(p.args[0])+"».")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fallo(salidaChoque, "«"+linea(p.args[0])+"» es un enlace a una carpeta que ya no existe. Bórralo y repite:\n  rm "+x+"\n  jh bajar "+x+p.banderasDeDestino())
	}
	if esRaizDeJig(real) {
		return p.ponerAlDia(real, p.args[0], dir)
	}
	if esRepoDeGit(real) {
		return p.esDeGit(dir)
	}
	// «jh bajar .» desde dentro de una carpeta de jig la pone al día entera.
	if raiz := raizDeJigSobre(real); raiz != "" && filepath.Clean(p.args[0]) == "." {
		return p.ponerAlDia(raiz, raiz, raiz)
	}
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	if nombre == "" {
		nombre = filepath.Base(dir)
	}
	nueva := filepath.Join(p.args[0], nombre)
	if _, err := os.Lstat(filepath.Join(dir, nombre)); err == nil {
		nueva = filepath.Join(p.args[0], nombre+"-jig")
	}
	orden := "jh bajar " + citar(nueva)
	if org != "" {
		orden += " --dueno " + citar(org)
	}
	if p.valores["nombre"] != "" || filepath.Base(nueva) != nombre {
		orden += " --nombre " + citar(nombre)
	}
	return fallo(salidaChoque, "«"+linea(p.args[0])+"» ya existe y no es una carpeta de jig: no se toca. Di una carpeta que no exista:\n  "+orden)
}

func esRaizDeJig(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".jig", "folder.json"))
	return err == nil
}

// raizDeJigSobre es la carpeta de «jig start» que es dir o la contiene; «» si ninguna.
func raizDeJigSobre(dir string) string {
	for {
		if esRaizDeJig(dir) {
			return dir
		}
		arriba := filepath.Dir(dir)
		if arriba == dir {
			return ""
		}
		dir = arriba
	}
}

// esRepoDeGit mira el disco sin git: una copia de trabajo o un repositorio desnudo.
func esRepoDeGit(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	_, errHead := os.Stat(filepath.Join(dir, "HEAD"))
	objetos, errObj := os.Stat(filepath.Join(dir, "objects"))
	return errHead == nil && errObj == nil && objetos.IsDir()
}

func (p *peticion) banderasDeDestino() string {
	s := ""
	for _, b := range []string{"dueno", "nombre", "visibilidad"} {
		if v := p.valores[b]; v != "" {
			s += " --" + b + " " + citar(v)
		}
	}
	return s
}

// esDeGit dice que la carpeta es de git y cómo seguir, con git o con jig.
func (p *peticion) esDeGit(dir string) error {
	x := citar(p.args[0])
	msg := "«" + linea(p.args[0]) + "» es un repositorio de git, no una carpeta de jig: no se toca.\nPara seguir con git:\n  jh bajar " + x + " --git" + p.banderasDeDestino()
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	if nombre == "" {
		nombre = filepath.Base(dir)
	}
	otra := citar(filepath.Clean(p.args[0]) + "-jig")
	if c := filepath.Base(filepath.Clean(p.args[0])); c == "." || c == ".." {
		otra = citar(dir + "-jig")
	}
	orden := "jh bajar " + otra
	if org != "" {
		orden += " --dueno " + citar(org)
	}
	orden += " --nombre " + citar(nombre)
	return fallo(salidaChoque, msg+"\nPara trabajar con jig, en otra carpeta:\n  "+orden)
}

// clonarProyecto baja el proyecto a una carpeta que todavía no existe.
func (p *peticion) clonarProyecto(dir string) error {
	x := citar(p.args[0])
	if p.marcas["estado"] {
		return uso("«" + linea(p.args[0]) + "» todavía no existe. Para bajarlo:\n  jh bajar " + x + p.banderasDeDestino())
	}
	if st, err := os.Stat(filepath.Dir(dir)); err != nil || !st.IsDir() {
		// «jh bajar org/proyecto», como las demás órdenes: aquí va una carpeta.
		if reProyecto.MatchString(p.args[0]) && p.valores["dueno"] == "" && p.valores["nombre"] == "" {
			org, nombre, _ := strings.Cut(p.args[0], "/")
			return uso("«jh bajar» pide una carpeta, no un proyecto. Para bajar " + linea(p.args[0]) + " a la carpeta «" + linea(nombre) + "»:\n  jh bajar " +
				citar(nombre) + " --dueno " + citar(org))
		}
		return uso("No existe la carpeta donde dejar «" + linea(p.args[0]) + "»: créala y repite.")
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	if org == "" {
		org = t.Personal
	}
	if org == "" {
		return p.sinEspacioPersonal(p.tr("de dónde"))
	}
	if nombre == "" {
		nombre = filepath.Base(dir)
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
	if ya == nil {
		return fallo(salidaNoExiste, linea(org+"/"+nombre)+" no existe en jighub o no lo ves. Si se llama de otra forma, dilo con --dueno y --nombre.")
	}
	if !reProyectoJig.MatchString(ya.JigProject) {
		return fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
	}
	if err := p.correrClon(t.Remoto+"/"+ya.JigProject, dir); err != nil {
		return err
	}
	if p.json() {
		crudo, err := json.Marshal(map[string]any{"project": ya, "folder": dir})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	if ya.ReceiveOnly {
		p.di("%s bajado a %s. Solo recibe: %s\nPara traer lo nuevo:\n  jh bajar %s", linea(ya.Org+"/"+ya.Slug), linea(p.args[0]), authz.ReceiveOnlyPhrase, x)
		return nil
	}
	p.di("%s bajado a %s. Para trabajar:\n  cd %s\n  jig land \"por qué\"\nPara traer lo nuevo:\n  jh bajar %s",
		linea(ya.Org+"/"+ya.Slug), linea(p.args[0]), x, x)
	return nil
}

// correrClon corre «jig clone», que no admite --json: su avance y el motivo, si no quiere, van por los errores.
func (p *peticion) correrClon(origen, destino string) error {
	correr := p.e.Jig
	if correr == nil {
		correr = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
			bin, err := rutaDeJig(p.e.Var)
			if err != nil {
				return nil, err
			}
			a := &avanceJig{w: p.err, ingles: p.ingles}
			defer a.latir("bajando")()
			cmd := exec.CommandContext(ctx, bin, args...)
			cmd.Dir, cmd.Env, cmd.Stderr = dir, entornoJig(ctx), a
			return cmd.Output()
		}
	}
	if _, err := correr(p.ctx, os.TempDir(), "clone", origen, destino); err != nil {
		return fallo(salidaOtro, "jig no pudo bajar el proyecto: su mensaje está arriba.")
	}
	return nil
}

// ponerAlDia trae lo nuevo a una carpeta de jig. «jig sync» une: lo que no ha entrado se queda, y antes guarda una foto.
// como es la carpeta tal como se nombra en lo que se dice; dir, su ruta completa.
func (p *peticion) ponerAlDia(raiz, como, dir string) error {
	x := citar(como)
	var estado struct {
		Project string `json:"project"`
		BaseTx  uint64 `json:"base_tx"`
		Draft   struct {
			Total int `json:"total"`
		} `json:"draft"`
	}
	if err := p.preguntarJig(raiz, &estado, "status"); err != nil {
		return err
	}
	if p.valores["dueno"] != "" || p.valores["nombre"] != "" {
		if err := p.mismoProyecto(estado.Project, como, dir); err != nil {
			return err
		}
	}

	if p.marcas["estado"] {
		var log struct {
			Records []struct {
				Tx uint64 `json:"tx"`
			} `json:"records"`
		}
		if err := p.preguntarJig(raiz, &log, "log", "-n", "1"); err != nil {
			return err
		}
		punta := estado.BaseTx
		if len(log.Records) > 0 {
			punta = max(punta, log.Records[0].Tx)
		}
		if p.json() {
			crudo, err := json.Marshal(map[string]any{"folder": raiz, "base_tx": estado.BaseTx, "tip": punta, "draft": estado.Draft.Total})
			if err != nil {
				return err
			}
			return escribeJSON(p.e.Salida, p.ocultos, crudo)
		}
		if punta == estado.BaseTx {
			p.di("%s está al día (@%d).", linea(como), punta)
		} else {
			p.di("jighub va por @%d y %s parte de @%d. Para traerlo:\n  jh bajar %s", punta, linea(como), estado.BaseTx, x)
		}
		if estado.Draft.Total > 0 {
			p.di("Archivos cambiados sin entrar: %d.", estado.Draft.Total)
		}
		return nil
	}

	var crudo json.RawMessage
	if err := p.preguntarJig(raiz, &crudo, "sync"); err != nil {
		return err
	}
	var r struct {
		Tip     uint64 `json:"tip"`
		Draft   int    `json:"draft"`
		Entered struct {
			Total int `json:"total"`
		} `json:"entered"`
		Conflicts []struct {
			Path string `json:"path"`
		} `json:"conflicts"`
		Skipped []string `json:"skipped"`
	}
	if json.Unmarshal(crudo, &r) != nil {
		return fallo(salidaOtro, "jig contestó algo que no se entiende.")
	}
	if len(r.Conflicts) > 0 {
		var rutas, pasos []string
		for _, c := range r.Conflicts {
			rutas = append(rutas, c.Path)
			if len(pasos) < maxEnLista {
				pasos = append(pasos, "jig resolve "+citar(c.Path))
			}
		}
		pasos = append([]string{"cd " + x}, pasos...)
		recibe := p.jigSoloRecibe(estado.Project)
		if !recibe {
			pasos = append(pasos, `jig land p.tr("por qué")`)
		}
		msg := "jighub y tú cambiasteis lo mismo en " + algunas(rutas, maxEnLista) + ".\nNo se perdió nada: arregla los tramos que jig marcó (<<<<<<<) y sigue:\n  " +
			strings.Join(pasos, "\n  ")
		if recibe {
			msg += "\n" + authz.ReceiveOnlyPhrase
		}
		f := fallo(salidaChoque, msg)
		f.json, _ = json.Marshal(map[string]any{"error": map[string]any{"code": "merge_conflict", "message": msg,
			"details": map[string]any{"paths": rutas, "steps": pasos}}})
		return f
	}
	if p.json() {
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	if r.Entered.Total == 0 {
		p.di("%s está al día (@%d).", linea(como), r.Tip)
	} else {
		p.di("Traído lo nuevo a %s: %d archivos (@%d).", linea(como), r.Entered.Total, r.Tip)
	}
	if len(r.Skipped) > 0 {
		p.di("jig no tocó: %s. Míralo con «jig status».", algunas(r.Skipped, maxEnLista))
	}
	switch {
	case r.Draft == 0:
	case p.jigSoloRecibe(estado.Project):
		p.di("Lo que no ha entrado sigue ahí, pero aquí no entra. %s", authz.ReceiveOnlyPhrase)
	default:
		p.di("Lo que no ha entrado sigue ahí. Para entrarlo:\n  cd %s\n  jig land \"por qué\"", x)
	}
	return nil
}

// mismoProyecto comprueba que --dueno y --nombre nombran el proyecto de esa carpeta.
func (p *peticion) mismoProyecto(deLaCarpeta, como, dir string) error {
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	if org == "" {
		t, err := p.dondeRecibe()
		if err != nil {
			return err
		}
		org = t.Personal
	}
	if nombre == "" {
		nombre = filepath.Base(dir)
	}
	if !reProyecto.MatchString(org + "/" + nombre) {
		return uso("«" + linea(org+"/"+nombre) + "» no sirve de organización/nombre.")
	}
	ya, err := p.buscarProyecto(org, nombre)
	if err != nil {
		return err
	}
	if ya == nil {
		return fallo(salidaNoExiste, linea(org+"/"+nombre)+" no existe en jighub o no lo ves.")
	}
	if !strings.EqualFold(ya.JigProject, deLaCarpeta) {
		return fallo(salidaChoque, "«"+linea(como)+"» es del proyecto de jig «"+linea(deLaCarpeta)+"», no de "+linea(org+"/"+nombre)+". Baja ese a otra carpeta:\n  jh bajar "+
			citar(nombre+"-jig")+" --dueno "+citar(org)+" --nombre "+citar(nombre))
	}
	return nil
}
