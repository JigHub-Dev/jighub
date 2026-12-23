package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

const usoRegistro = "uso: jighub admin registro [cerrar|invitacion|como-config | dominios <lista|ninguno> | bloqueados <lista|ninguno>]"

// adminRegistro dice quién puede crear una cuenta y lo cierra o lo devuelve a la configuración: lo mismo que /admin/altas,
// para cuando no se puede entrar en la web. «como-config» quita también los dominios puestos allí. «dominios» y
// «bloqueados» sustituyen la lista entera; «ninguno» la quita. allowed es JIGHUB_SIGNUP_DOMAINS.
func adminRegistro(ctx context.Context, pool *pgxpool.Pool, configured string, allowed, args []string, out io.Writer) error {
	list := len(args) > 1 && (args[0] == "dominios" || args[0] == "bloqueados")
	if len(args) > 1 && !list {
		return errors.New(usoRegistro)
	}
	q := store.New(pool)
	rules, err := accounts.ReadSignupRules(ctx, q)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "cerrar":
			rules.Policy = "closed"
		case "invitacion":
			rules.Policy = "invite"
		case "como-config":
			rules = accounts.SignupRules{}
		case "dominios", "bloqueados":
			if !list {
				return errors.New(usoRegistro)
			}
			var domains []string
			if text := strings.Join(args[1:], " "); text != "ninguno" {
				if domains, err = accounts.ParseDomains(text); err != nil {
					return err
				}
			}
			if args[0] == "dominios" {
				rules.Domains = domains
			} else {
				rules.Blocked = domains
			}
			if err := accounts.CheckSignupRules(rules, allowed); err != nil {
				return err
			}
		default:
			return errors.New(usoRegistro)
		}
		if err := accounts.WriteSignupRules(ctx, q, rules, nil); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{ActorKind: "person", Action: audit.SignupRulesChanged, ResourceKind: "instance", ResourceID: "altas",
			Detail: map[string]any{"registro": rules.Policy, "dominios": rules.Domains, "bloqueados": rules.Blocked, "por": "administración del servidor"}}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Registro que rige: %s\nEn la configuración (JIGHUB_SIGNUP): %s\n", accounts.StricterPolicy(configured, rules.Policy), configured)
	switch {
	case rules.Empty():
		fmt.Fprintln(out, "No hay nada cerrado desde la administración.")
	default:
		if rules.Policy != "" {
			fmt.Fprintln(out, "Cerrado desde la administración:", rules.Policy)
		}
		if len(rules.Domains) > 0 {
			fmt.Fprintln(out, "Solo estos dominios:", strings.Join(rules.Domains, ", "))
		}
		if len(rules.Blocked) > 0 {
			fmt.Fprintln(out, "Dominios bloqueados:", strings.Join(rules.Blocked, ", "))
		}
	}
	return nil
}
