package terminal

// Qué jighub usa cada carpeta. Lo apunta la persona y vive en su configuración, no en el proyecto: un repositorio que se
// clona no puede decidir a qué servidor van sus órdenes.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"jighub/internal/terminalid"
)

const archivoCarpetas = "carpetas.json"

func ordenesServidores() []orden {
	return []orden{
		{ruta: "servidor usar", args: "<dirección>", n: 1, sinJSON: true, hacer: (*peticion).servidorUsar,
			ayuda: "En esta carpeta y las de dentro, las órdenes van a ese jighub. Hace falta haber entrado en él."},
		{ruta: "servidor soltar", n: 0, sinJSON: true, hacer: (*peticion).servidorSoltar,
			ayuda: "Quita el servidor apuntado a esta carpeta."},
	}
}

// carpetas es el apunte de carpeta a servidor.
func (a almacen) carpetas() (map[string]string, error) {
	ruta := filepath.Join(a.dir, archivoCarpetas)
	raw, err := os.ReadFile(ruta)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	m := map[string]string{}
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return nil, fallo(salidaOtro, "No se pudo leer "+ruta+": bórralo y vuelve a apuntar las carpetas.")
	}
	return m, nil
}

func (a almacen) guardarCarpetas(m map[string]string) error {
	if err := a.preparar(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		err = reemplazar(filepath.Join(a.dir, archivoCarpetas), bytes.NewReader(raw), 0o600)
	}
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en "+a.dir+".")
	}
	return nil
}

// enDisco deja una ruta absoluta y sin enlaces, para que la misma carpeta se llame siempre igual.
func (p *peticion) enDisco(dir string) (string, error) {
	base := p.e.Dir
	if base == "" {
		var err error
		if base, err = os.Getwd(); err != nil {
			return "", fallo(salidaOtro, "No se sabe en qué carpeta estás.")
		}
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Clean(dir), nil
}

// carpetaDeLaOrden es la que la orden va a leer, si nombra una; si no, en la que estás.
func (p *peticion) carpetaDeLaOrden() (string, error) {
	dir := p.valores["carpeta"]
	switch p.orden {
	case "subir", "bajar":
		dir = p.args[0]
	case "subir-varios":
		if len(p.args) > 0 {
			dir = p.args[0]
		}
	case "doctor": // su argumento puede ser un proyecto, y entonces la carpeta es en la que estás
		if len(p.args) > 0 && !reProyecto.MatchString(p.args[0]) {
			dir = p.args[0]
		}
	case "gasto importar": // su --carpeta son sesiones de agente, no el proyecto
		dir = ""
	}
	return p.enDisco(dir)
}

// servidorDeLaCarpeta es el apuntado a la carpeta de la orden o a la más cercana que la contiene; «» si ninguna.
func (p *peticion) servidorDeLaCarpeta() (string, error) {
	m, err := p.alm.carpetas()
	if err != nil || len(m) == 0 {
		return "", err
	}
	dir, err := p.carpetaDeLaOrden()
	if err != nil {
		return "", err
	}
	for {
		if base, ok := m[dir]; ok {
			return servidor(base)
		}
		arriba := filepath.Dir(dir)
		if arriba == dir {
			return "", nil
		}
		dir = arriba
	}
}

func (p *peticion) servidorUsar() error {
	base, err := servidor(p.args[0])
	if err != nil {
		return err
	}
	if err := p.alm.raizPrivada(); err != nil {
		return err
	}
	if _, err := p.alm.de(base).leerPropia(); errors.Is(err, errSinSesion) {
		return fallo(salidaSesion, "No has entrado en "+base+". Usa: "+terminalid.Nombre+" entrar "+base)
	} else if err != nil {
		return err
	}
	dir, err := p.enDisco("")
	if err != nil {
		return err
	}
	m, err := p.alm.carpetas()
	if err != nil {
		return err
	}
	m[dir] = base
	if err := p.alm.guardarCarpetas(m); err != nil {
		return err
	}
	p.di("En %s se usa %s.", dir, base)
	return nil
}

func (p *peticion) servidorSoltar() error {
	dir, err := p.enDisco("")
	if err != nil {
		return err
	}
	m, err := p.alm.carpetas()
	if err != nil {
		return err
	}
	if _, ok := m[dir]; !ok {
		p.di("Esta carpeta no tenía ningún servidor apuntado.")
		return nil
	}
	delete(m, dir)
	if err := p.alm.guardarCarpetas(m); err != nil {
		return err
	}
	p.di("Quitado el servidor de %s.", dir)
	return nil
}
