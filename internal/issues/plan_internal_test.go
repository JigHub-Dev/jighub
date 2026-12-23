package issues

import (
	"errors"
	"fmt"
	"testing"
)

func TestPlanShape(t *testing.T) {
	task := func(id string, on ...string) PlanTask { return PlanTask{ID: id, Title: id, BlockedBy: on} }
	many := make([]PlanTask, PlanMaxTasks+1)
	for k := range many {
		many[k] = task(fmt.Sprintf("t%d", k))
	}
	for name, tasks := range map[string][]PlanTask{
		"sin tareas":         nil,
		"demasiadas":         many,
		"sin id":             {task("")},
		"id repetido":        {task("a"), task("a")},
		"de sí misma":        {task("a", "a")},
		"desconocida":        {task("a", "z")},
		"ciclo":              {task("a", "c"), task("b", "a"), task("c", "b")},
		"prioridad sin cola": {{ID: "a", Title: "a", Priority: "alta"}},
	} {
		if _, err := planShape(PlanInput{Title: "p", Tasks: tasks}); !errors.Is(err, ErrPlan) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Una tarea puede depender de otra que va después, y repetirla no la cuenta dos veces.
	items, err := planShape(PlanInput{Title: "p", Tasks: []PlanTask{task("a", "b", "b"), task("b")}})
	if err != nil || len(items) != 3 || len(items[1].blockedBy) != 1 || items[1].blockedBy[0] != 2 {
		t.Fatalf("%+v %v", items, err)
	}
}

// Sin cola, la talla y las carpetas se aceptan y quedan apuntadas para cuando una persona encole la tarea.
func TestPlanShapeSinColaApunta(t *testing.T) {
	items, err := planShape(PlanInput{Title: "p", Tasks: []PlanTask{{ID: "a", Title: "a", Folders: []string{"docs/"}, Size: "grande"}}})
	if err != nil || items[1].queue || len(items[1].folders) != 1 || items[1].folders[0] != "docs" || SizeLabel(items[1].size) != "grande" {
		t.Fatalf("%+v %v", items, err)
	}
}

func TestPlanShapeQueueWants(t *testing.T) {
	items, err := planShape(PlanInput{Title: "p", Tasks: []PlanTask{{ID: "a", Title: "a", Queue: true, Folders: []string{"docs/"}, Size: "grande", Level: "medio"}}})
	if err != nil || len(items[1].folders) != 1 || items[1].folders[0] != "docs" || SizeLabel(items[1].size) != "grande" || LevelLabel(items[1].level) != "medio" {
		t.Fatalf("%+v %v", items, err)
	}
	for _, c := range []struct {
		task PlanTask
		want error
	}{
		{PlanTask{ID: "a", Title: "a", Queue: true, Size: "enorme"}, ErrQueueSize},
		{PlanTask{ID: "a", Title: "a", Queue: true, Level: "sumo"}, ErrQueueLevel},
	} {
		if _, err := planShape(PlanInput{Title: "p", Tasks: []PlanTask{c.task}}); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.task, err)
		}
	}
}

func TestStepState(t *testing.T) {
	for _, c := range []struct {
		it      *QueueItem
		blocked bool
		status  string
		want    string
	}{
		{nil, false, "todo", StepPending},
		{nil, false, "doing", StepDoing},
		{nil, true, "doing", StepBlocked},
		{&QueueItem{Holder: "claude", MaxTries: 3}, true, "todo", StepDoing},
		{&QueueItem{Awaiting: true, MaxTries: 3}, false, "todo", StepDoing},
		{&QueueItem{Tries: 3, MaxTries: 3}, false, "todo", StepFailed},
		{&QueueItem{Tries: 1, MaxTries: 3}, false, "todo", StepPending},
		{&QueueItem{Blocked: true, MaxTries: 3}, false, "todo", StepBlocked},
	} {
		if got := stepState(c.it, c.blocked, c.status); got != c.want {
			t.Errorf("%+v %v %s: %s", c.it, c.blocked, c.status, got)
		}
	}
}
