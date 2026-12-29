package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/tope"
)

// Las tareas que leen muchos archivos apartan memoria de la parte de fondo de tope.Heavy. Sin sitio se aplazan sin gastar
// intento: no falló nada.
// memoryBusyWait es lo que se aplaza una tarea que no encontró memoria.
const memoryBusyWait = 30 * time.Second

const (
	blameMemory    = 24 << 20 // un archivo
	indexingMemory = 80 << 20 // los símbolos del código de una foto
)

// MemoryWeights son las tareas de fondo que apartan memoria.
func MemoryWeights() []tope.Weight {
	return []tope.Weight{
		{Name: "autoría de un archivo", Min: blameMemory, Max: blameMemory},                       // idioma: no: solo lo lee su prueba
		{Name: "indexar símbolos", Min: indexingMemory, Max: indexingMemory},                      // idioma: no: solo lo lee su prueba
		{Name: "dependencias de un proyecto", Min: depsMemory, Max: depsMemory},                   // idioma: no: solo lo lee su prueba
		{Name: "exportar un proyecto entero", Min: projectExportMemory, Max: projectExportMemory}, // idioma: no: solo lo lee su prueba
	}
}

func reserveIndexing(ctx context.Context, bytes int64) (context.Context, func(), error) {
	held, release, err := tope.Heavy.Reserve(ctx, bytes)
	var full *tope.MemoryError
	if errors.As(err, &full) && !full.TooBig {
		err = river.JobSnooze(memoryBusyWait)
	}
	return held, release, err
}
