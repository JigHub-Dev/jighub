package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/arranque"
	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/llaves"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
)

func ajustesDeArranque(cfg config.Config, sinClaveVale bool) arranque.Ajustes {
	return arranque.Ajustes{SecretKey: cfg.SecretKey, DataDir: cfg.DataDir, SinClaveVale: sinClaveVale}
}

// escribeEnLaBase son las órdenes que antes de escribir miran que la base y la clave son las de la instalación.
func escribeEnLaBase(args []string) bool {
	return slices.Contains([]string{"migrar", "crear-dueno", "rotar-claves"}, args[0]) ||
		(args[0] == "claves" && len(args) > 1)
}

// adminComprobarArranque mira lo que «serve» mira antes de escribir nada, y nada más: no migra, no crea la clave ni deja
// nada atendiendo. Es para quien actualiza: se corre con la versión nueva antes de parar la que atiende.
func adminComprobarArranque(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, out io.Writer) error {
	if err := cfg.ExigeJigd(); err != nil {
		return err
	}
	if cfg.Mode == config.ModeCloud {
		if err := rls.VerifyRole(ctx, pool); err != nil {
			return err
		}
	}
	if err := arranque.Comprobar(ctx, pool, ajustesDeArranque(cfg, false)); err != nil {
		return err
	}
	fmt.Fprintln(out, "los ajustes, la base, la carpeta de datos y la clave valen para arrancar") // idioma: no
	return nil
}

// adminEmpezarDeCero es la salida de quien quiere una instalación nueva sobre una carpeta de datos que ya tuvo cuentas.
func adminEmpezarDeCero(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "--confirmar" {
		return errors.New("uso: jighub admin empezar-de-cero --confirmar\n" +
			"Deja arrancar como instalación nueva con la base vacía. Lo que tenía la base de antes no vuelve sin restaurar un respaldo.")
	}
	e, err := arranque.Mirar(ctx, pool, cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if e.Cuentas {
		return errors.New("la base tiene cuentas: no hay nada que empezar de cero y no se cambió nada")
	}
	habia, err := arranque.Olvidar(cfg.DataDir)
	if err != nil {
		return err
	}
	if !habia {
		fmt.Fprintln(out, "la carpeta de datos no era de una instalación con cuentas: no se cambió nada")
		return nil
	}
	fmt.Fprintln(out, "hecho: arranca jighub. La primera cuenta se crea con el código que sale en su registro.")
	return nil
}

// adminClavePerdida deja seguir con una clave nueva cuando la de antes se perdió para siempre.
func adminClavePerdida(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "--confirmar" {
		return errors.New("uso: jighub admin clave-perdida --confirmar\n" +
			"Solo si la clave de cifrado se perdió para siempre, con la que vas a usar ya puesta. Lo cifrado con la de antes no se\n" +
			"recupera (docs/DESPLIEGUE.md, «Se perdió la clave de cifrado»).")
	}
	e, err := arranque.Mirar(ctx, pool, cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if !e.Cifrado {
		return errors.New("no hay nada cifrado en la base: arranca jighub sin más; no se cambió nada")
	}
	if e.Abre {
		return errors.New("esta clave sí abre lo guardado: no está perdida y no se cambió nada")
	}
	master, err := secretbox.LoadMasterKey(cfg.SecretKey, cfg.DataDir) // sin ninguna, crea secret.key
	if err != nil {
		return err
	}
	if err := adminRotateKeys(ctx, cfg, pool, []string{"--ya"}, io.Discard); err != nil {
		return err
	}
	fmt.Fprintln(out, "claves de firma nuevas; las de antes dejan de publicarse")
	var hay bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('installation_keys') IS NOT NULL").Scan(&hay); err != nil {
		return err
	}
	if hay {
		filas, err := llaves.Listar(ctx, pool)
		if err != nil {
			return err
		}
		for _, f := range filas {
			if derivadas[f.Nombre] == nil {
				continue
			}
			if err := renovarDerivada(ctx, pool, master, f.Nombre, out); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(out, "hecho: arranca jighub. Vuelve a crear los webhooks y lo demás que guardaba un secreto (SSO, espejos,\n"+
		"importaciones, secretos de tareas, envío de la auditoría); a quien entraba con códigos: jighub admin dos-pasos-quitar <usuario>.")
	return nil
}

// adminCodigoRegistro dice dónde se crea la primera cuenta.
func adminCodigoRegistro(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, out io.Writer) error {
	e, err := arranque.Mirar(ctx, pool, cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if e.Cuentas {
		return errors.New("ya hay cuentas: el código solo sirve para la primera")
	}
	if auth.IPAddress(cfg.BaseURL) {
		return errors.New("con una dirección IP no hay passkeys: crea al dueño con «jighub admin crear-dueno <usuario>»")
	}
	master, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, arranque.DireccionRegistro(cfg.BaseURL, master))
	return nil
}
