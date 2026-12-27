package textos

import (
	"context"

	"jighub/internal/idioma"
)

// Por qué la cola no da nada (issues/cola_sin_tarea.go), que se arma en español y aquí se dice en el idioma de quien pide.
var colaSinTarea = []idioma.Texto{
	t("an agent already has them", "ya los tiene un agente"),
	t("handing out from the queue is paused", "el reparto de la cola está pausado"),
	t("belong to a paused plan", "son de un plan en pausa"),
	t("their text changed: a person who manages issues (not an agent) has to read them again and put them back, on each issue page or with “jh cola poner <org/project> <number>”", "cambió su texto: una persona que gestiona issues (no un agente) tiene que releerlos y volver a ponerlos, en la ficha de cada uno o con «jh cola poner <org/proyecto> <número>»"),
	t("used up their attempts: they wait for a person", "agotaron sus intentos: esperan a una persona"),
	t("went over their token or time limit", "pasaron su tope de tokens o de tiempo"),
	t("delivered, waiting for the tests", "entregados, esperando las pruebas"),
	t("blocked by another open issue", "bloqueados por otro issue abierto"),
	t("waiting for a person to answer a question", "esperan que una persona conteste una pregunta"),
	t("you released them", "los soltaste tú"),
	t("assigned to someone else", "asignados a otro"),
	t("split: they wait for their open sub-issues", "repartidos: esperan sus sub-issues abiertos"),
	t("ask for knowledge you didn’t declare (can)", "piden saber algo que no declaraste (can)"),
	t("touch folders you didn’t declare (folders)", "tocan carpetas que no declaraste (folders)"),
	t("are bigger than your size (max_size)", "son de una talla mayor que la tuya (max_size)"),
	t("ask for a higher level than yours (level)", "piden un nivel mayor que el tuyo (level)"),
	t("fall outside the rules a person set for your agent", "quedan fuera de las reglas que una persona puso a tu agente"),
	t("another agent is in their folders", "otro agente está en sus carpetas"),
}

// ColaSinTareaMotivo es reason, uno de esos motivos en español, en el idioma de ctx; lo que no se reconoce, como está.
func ColaSinTareaMotivo(ctx context.Context, reason string) string {
	for _, x := range colaSinTarea {
		if reason == x.En(idioma.ES) {
			return x.T(ctx)
		}
	}
	return reason
}
