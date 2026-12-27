package auditstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// event es un hecho listo para salir.
type event struct {
	ID             int64
	At             time.Time
	Action, Result string
	Record         map[string]any
}

// encode arma el cuerpo de un lote en el formato del destino.
func encode(format, host string, events []event) (body []byte, contentType string, err error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	switch format {
	case FormatJSONL:
		for _, e := range events {
			if err := enc.Encode(e.Record); err != nil {
				return nil, "", err
			}
		}
		return buf.Bytes(), "application/x-ndjson", nil
	case FormatSplunk:
		// HEC admite varios objetos seguidos en una petición; time va en segundos con milisegundos.
		for _, e := range events {
			if err := enc.Encode(map[string]any{"time": json.Number(fmt.Sprintf("%d.%03d", e.At.Unix(), e.At.Nanosecond()/1e6)), "host": host,
				"source": "jighub", "sourcetype": "jighub:audit", "event": e.Record}); err != nil {
				return nil, "", err
			}
		}
		return buf.Bytes(), "application/json", nil
	case FormatDatadog:
		// Sin atributo de fecha: Datadog descarta en silencio lo fechado hace más de 18 horas, que es justo lo que llega
		// después de una pausa. La fecha del hecho va en jighub.at.
		list := make([]map[string]any, len(events))
		for i, e := range events {
			list[i] = map[string]any{"ddsource": "jighub", "service": "jighub", "hostname": host, "ddtags": "source:audit",
				"message": e.Action + " " + e.Result, "jighub": e.Record}
		}
		if err := enc.Encode(list); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "application/json", nil
	}
	return nil, "", fmt.Errorf("auditoría: formato desconocido %q", format) // idioma: no
}

// objectKey es el nombre del objeto de un lote. Depende solo de lo que lleva: un reintento reescribe el mismo.
func objectKey(prefix string, first, last event, n int) string {
	return fmt.Sprintf("%saudit/%s/%d-%d-%d.jsonl", prefix, first.At.UTC().Format("2006/01/02"), first.ID, last.ID, n)
}
