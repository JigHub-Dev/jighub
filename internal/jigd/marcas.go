package jigd

import "context"

// DiaryMark dice hasta dónde llega el diario de un tronco: Seq es el del último suceso que cambió algo (ni un acceso ni la foto de
// una carpeta), y no se compara entre Epoch distintos.
type DiaryMark struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

// DiaryMarks es la marca de cada tronco de un proyecto, el principal incluido.
type DiaryMarks map[string]DiaryMark

// DiaryMarks pregunta las de todos los proyectos de una vez. offered falso: este jigd es anterior a `diaries` (y a los avisos
// `upload_started` y `upload_ended`, que son de la misma versión).
func (c *Client) DiaryMarks(ctx context.Context) (all map[string]DiaryMarks, offered bool, err error) {
	var out struct {
		Diaries map[string]DiaryMarks `json:"diaries"`
	}
	err = c.Call(ctx, "projects", map[string]any{"diaries": true}, &out)
	return out.Diaries, out.Diaries != nil, err
}
