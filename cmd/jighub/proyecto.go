package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/cambiomotor"
	"jighub/internal/config"
	"jighub/internal/web"
)

const usoProyecto = "uso: jighub admin proyecto motor <org/proyecto> <nombre-nuevo-en-jig> [--confirmar]"

// adminProyecto cambia el proyecto de jig que hay detrás de un proyecto (internal/cambiomotor). Sin --confirmar solo lo cuenta.
func adminProyecto(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	confirm := len(args) == 4 && args[3] == "--confirmar"
	if confirm {
		args = args[:3]
	}
	if len(args) != 3 || args[0] != "motor" {
		return errors.New(usoProyecto)
	}
	org, project, ok := strings.Cut(args[1], "/")
	if !ok || org == "" || project == "" {
		return errors.New(usoProyecto)
	}
	jd, err := jigdDeOrden(cfg, pool)
	if err != nil {
		return err
	}
	return cambiarMotor(ctx, pool, jd, web.JigdSink(jd), org, project, args[2], confirm, out)
}

func cambiarMotor(ctx context.Context, pool *pgxpool.Pool, jig cambiomotor.Jig, sink accounts.VisibilitySink, org, project, name string, confirm bool, out io.Writer) error {
	plan, err := cambiomotor.Replace(ctx, pool, jig, sink, org, project, name, confirm)
	if errors.Is(err, cambiomotor.ErrBlocked) {
		fmt.Fprintf(out, "%s/%s sigue en «%s». Atado a cambios de ese proyecto:\n", org, project, plan.Old)
		contar(out, plan.Blocking)
		return err
	}
	if err != nil {
		return err
	}
	switch {
	case plan.Done:
		fmt.Fprintf(out, "Hecho: %s/%s pasó del proyecto de jig «%s» a «%s» (punta @%d). La dirección no cambia.\n", org, project, plan.Old, plan.New, plan.Tip)
	case plan.Exists:
		fmt.Fprintf(out, "ENSAYO, no se cambió nada. %s/%s pasaría del proyecto de jig «%s» a «%s», que ya está en jig (punta @%d).\n", org, project, plan.Old, plan.New, plan.Tip)
	default:
		fmt.Fprintf(out, "ENSAYO, no se cambió nada. %s/%s pasaría del proyecto de jig «%s» a «%s», que se crearía vacío en jig.\n", org, project, plan.Old, plan.New)
		fmt.Fprintln(out, "Si vas a subirle historia, súbela antes: lo que entre después se avisa como nuevo y sus «cierra #N» cierran issues.")
	}
	if plan.Swap != "" {
		fmt.Fprintf(out, "«%s» es hoy el proyecto de jig de %s/%s: se intercambian, y %s/%s se queda con «%s», privado.\n", plan.New, org, plan.Swap, org, plan.Swap, plan.Old)
	}
	fmt.Fprintf(out, "Se conserva: issues, wiki, estrellas, roles, ajustes y la visibilidad (%s).\n", plan.Visibility)
	if len(plan.Kept) > 0 {
		fmt.Fprintf(out, "Se conserva pero nombra @N del proyecto «%s», revísalo:\n", plan.Old)
		contar(out, plan.Kept)
	}
	if len(plan.Emptied) > 0 {
		if plan.Done {
			fmt.Fprintln(out, "Vaciado (filas leídas del tronco anterior):")
		} else {
			fmt.Fprintln(out, "Se vaciaría (filas leídas del tronco anterior):")
		}
		contar(out, plan.Emptied)
	}
	if plan.Mirrors > 0 {
		fmt.Fprintf(out, "Espejos que quedan en pausa: %d.\n", plan.Mirrors)
	}
	if plan.Visibility == "public" {
		fmt.Fprintln(out, "Es público: la historia nueva se verá sin que el escaneo de claves la haya mirado antes.")
	}
	fmt.Fprintf(out, "El proyecto «%s» no se borra de jig: queda apartado y privado.\n", plan.Old)
	fmt.Fprintln(out, "No se cubre: lo que vive en jig (jig.toml, zonas, marcadores y etiquetas de las versiones, troncos, cuota, permiso de ejecución, espejo de jig), las carpetas de trabajo y los runners arrancados con el nombre anterior.")
	for _, w := range plan.Warnings {
		fmt.Fprintln(out, "Aviso:", w)
	}
	if plan.Done {
		fmt.Fprintln(out, "Reinicia jighub para soltar lo que tiene en memoria.")
		fmt.Fprintf(out, "Para volver: jighub admin proyecto motor %s/%s %s --confirmar\n", org, project, plan.Old)
	} else {
		fmt.Fprintf(out, "Para hacerlo: jighub admin proyecto motor %s/%s %s --confirmar\n", org, project, plan.New)
	}
	return nil
}

func contar(out io.Writer, list []cambiomotor.Count) {
	for _, c := range list {
		fmt.Fprintf(out, "  %s: %d\n", c.Name, c.N)
	}
}
