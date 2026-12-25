package main

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/integridad"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const usoIntegridad = "uso: jighub admin integridad [--sumas]"

// adminIntegridad comprueba que estén los repositorios de los proyectos y los archivos que dice la base. Sale con error si
// falta algo o no se pudo revisar todo.
func adminIntegridad(args []string, out io.Writer) error {
	f := flag.NewFlagSet("integridad", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	sumas := f.Bool("sumas", false, "lee cada archivo entero y compara su SHA-256")
	if err := f.Parse(args); err != nil || f.NArg() > 0 {
		return errors.New(usoIntegridad)
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := connectDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	jd, err := jigdDeOrden(cfg, pool)
	if err != nil {
		return err
	}
	inf := integridad.Revisar(ctx, pool, jd, cfg.DataDir, integridad.Opciones{Sumas: *sumas})
	integridad.Escribir(out, inf, true)
	if !inf.OK || !inf.Complete {
		return errors.New("la comprobación de integridad no salió limpia")
	}
	return nil
}

// jigdDeOrden es el cliente de jigd de una orden suelta: por el socket o, con JIGHUB_JIGD_URL, por red como el servidor.
func jigdDeOrden(cfg config.Config, pool *pgxpool.Pool) (*jigd.Client, error) {
	if err := cfg.ExigeJigd(); err != nil {
		return nil, err
	}
	if cfg.JigdURL == "" {
		return jigd.New(cfg.JigdSocket), nil
	}
	q := store.New(db.Joined{Pool: pool})
	issuer := &jigdauth.Issuer{Iss: cfg.BaseURL, Aud: cfg.JigdAudiences[0], Accounts: q, Authz: authz.New(q)}
	master, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	// Las mismas claves de firma que el servidor: sin ellas el emisor no da ningún token y jigd no se entera de nada.
	keys, err := tokens.NewKeyring(rls.Maintenance(context.Background(), "órdenes de administración en la terminal"), q, master)
	if err != nil {
		return nil, err
	}
	issuer.SetKeys(keys)
	return jigd.NewNet(jigd.NetConfig{URL: cfg.JigdURL, PublicURL: cfg.JigdPublicURL, CAFile: cfg.JigdCAFile, Auth: issuer})
}
