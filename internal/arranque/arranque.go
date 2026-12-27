// Package arranque mira, antes de que jighub escriba nada, que la base y la clave de cifrado son las de la instalación
// (docs/design/10-operations.md), y da el código con el que se crea la primera cuenta.
package arranque

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/rotarsecreto"
	"jighub/internal/secretbox"
)

// marca es el archivo de la carpeta de datos que dice que la instalación ya tuvo cuentas. Va en los respaldos con ella.
const marca = "instalacion-con-cuentas"

const ordenes = "Con Docker Compose, las órdenes «jighub …» se corren así: docker compose run --rm jighub …" // idioma: no

// DB es lo que hace falta de la base (lo cumple *pgxpool.Pool).
type DB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

// Ajustes es lo que se mira de la configuración.
type Ajustes struct {
	SecretKey string // JIGHUB_SECRET_KEY; vacía, secret.key de DataDir
	DataDir   string
	// SinClaveVale: no tener clave ninguna no es un fallo (órdenes que no la necesitan, como «admin migrar»).
	SinClaveVale bool
}

// Estado es lo que hay en la base. No cambia nada.
type Estado struct {
	Cuentas bool // hay alguna cuenta
	Cifrado bool // hay algo cifrado con la clave de la instalación
	Abre    bool // la clave, o la anterior si se está cambiando, abre algo de ello
	Clave   bool // hay clave: JIGHUB_SECRET_KEY o secret.key
}

// Mirar lee el estado de la base en una transacción de solo lectura. Sirve con el esquema vacío o de una versión anterior.
func Mirar(ctx context.Context, db DB, secretKey, dataDir string) (Estado, error) {
	var e Estado
	var claves [][]byte
	master, err := claveQueHay(secretKey, dataDir)
	switch {
	case err == nil:
		e.Clave, claves = true, secretbox.Claves(master)
	case !errors.Is(err, secretbox.ErrSinClave):
		return e, err
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return e, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var hay bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('users') IS NOT NULL").Scan(&hay); err != nil {
		return e, err
	}
	if hay {
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&e.Cuentas); err != nil {
			return e, err
		}
	}
	e.Cifrado, e.Abre, err = rotarsecreto.Abre(ctx, tx, claves)
	return e, err
}

// claveQueHay es la clave maestra sin crear ninguna.
func claveQueHay(secretKey, dataDir string) ([]byte, error) {
	if secretKey != "" {
		return secretbox.LoadMasterKey(secretKey, "")
	}
	return secretbox.LoadExistingMasterKey("", dataDir)
}

// Comprobar falla, sin haber escrito nada, si la base no tiene cuentas y la carpeta de datos es de una instalación que las
// tenía, o si hay cosas cifradas y la clave no abre ninguna. Sin nada cifrado cualquier clave vale.
func Comprobar(ctx context.Context, db DB, a Ajustes) error {
	e, err := Mirar(ctx, db, a.SecretKey, a.DataDir)
	if err != nil {
		return err
	}
	if !e.Cuentas && Marcada(a.DataDir) {
		return fmt.Errorf("no sigo: la base de datos no tiene ninguna cuenta y la carpeta de datos (%s) es de una instalación que ya las tenía. No se cambió nada.\n"+ // idioma: no
			"Suele ser que el volumen de PostgreSQL se perdió o que JIGHUB_DATABASE_URL apunta a otra base.\n"+ // idioma: no
			"  1. Revisa JIGHUB_DATABASE_URL y el volumen de la base.\n"+ // idioma: no
			"  2. Si la base se perdió, restaura un respaldo: docs/DESPLIEGUE.md, «Respaldos y restauración».\n"+ // idioma: no
			"  3. Si quieres empezar de cero a propósito: jighub admin empezar-de-cero --confirmar\n%s", a.DataDir, ordenes) // idioma: no
	}
	if !e.Cifrado || e.Abre || (!e.Clave && a.SinClaveVale) {
		return nil
	}
	que := "la clave de JIGHUB_SECRET_KEY no abre nada de lo que hay cifrado en la base: no es la de esta instalación" // idioma: no
	switch {
	case !e.Clave:
		que = fmt.Sprintf("la base tiene cosas cifradas y no hay clave: ni JIGHUB_SECRET_KEY ni el archivo secret.key en la carpeta de datos (%s)", a.DataDir) // idioma: no
	case a.SecretKey == "":
		que = fmt.Sprintf("la clave del archivo secret.key (%s) no abre nada de lo que hay cifrado en la base: no es la de esta instalación", a.DataDir) // idioma: no
	}
	return fmt.Errorf("no sigo: %s. No se cambió nada.\n"+ // idioma: no
		"  1. Pon la clave de antes (la de tu copia del .env, o el secret.key de un respaldo) y arranca.\n"+ // idioma: no
		"  2. Si la estabas cambiando, o restauraste un respaldo anterior al cambio, pon la de antes en JIGHUB_SECRET_KEY_ANTERIOR (docs/ROTAR-CLAVES.md).\n"+ // idioma: no
		"  3. Si se perdió para siempre, con la clave que vas a usar ya puesta: jighub admin clave-perdida --confirmar\n"+ // idioma: no
		"     (antes lee qué se pierde: docs/DESPLIEGUE.md, «Se perdió la clave de cifrado»).\n%s", que, ordenes) // idioma: no
}

// Marcada dice si la carpeta de datos es de una instalación que ya tuvo cuentas.
func Marcada(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dataDir, marca))
	return err == nil
}

// Marcar lo apunta en la carpeta de datos. Sin carpeta no hace nada.
func Marcar(dataDir string) error {
	if dataDir == "" || Marcada(dataDir) {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	const texto = "Esta carpeta es de una instalación de jighub que ya tiene cuentas (docs/DESPLIEGUE.md). No la borres.\n" // idioma: no
	return os.WriteFile(filepath.Join(dataDir, marca), []byte(texto), 0o644)
}

// Olvidar quita la marca: es para empezar de cero a propósito. Devuelve si la había.
func Olvidar(dataDir string) (bool, error) {
	if dataDir == "" {
		return false, nil
	}
	err := os.Remove(filepath.Join(dataDir, marca))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// CodigoRegistro es el código con el que se crea la primera cuenta. Sale de la clave maestra: es el mismo en todos los
// procesos y tras reiniciar, y solo lo ve quien lee el registro del servidor.
func CodigoRegistro(master []byte) string {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("jighub:codigo-de-registro"))
	return hex.EncodeToString(mac.Sum(nil)[:10])
}

// CodigoVale compara lo escrito con el código.
func CodigoVale(codigo, escrito string) bool {
	escrito = strings.ToLower(strings.TrimSpace(escrito))
	return codigo != "" && subtle.ConstantTimeCompare([]byte(codigo), []byte(escrito)) == 1
}

// DireccionRegistro es la página donde se crea la primera cuenta, con su código.
func DireccionRegistro(baseURL string, master []byte) string {
	return strings.TrimRight(baseURL, "/") + "/registro?codigo=" + CodigoRegistro(master)
}
