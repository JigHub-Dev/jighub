package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// `expect_project_id` y `expect_head` viajan juntos y solo con un jigd que anuncia `delete_expect_head`: sin ella, como siempre.
func TestExpectDeleteSoloConLaCapacidad(t *testing.T) {
	heads := map[string]uint64{"principal": 7, "v1": 3}
	for name, caps := range map[string][]string{"con la capacidad": {CapDeleteExpectHead}, "sin ella": {CapRevert, "expect_project_id"}} {
		var got map[string]any
		c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			if op == "ping" {
				return map[string]any{"pid": 1, "capabilities": caps}, nil
			}
			got = args
			return map[string]any{"project": "p", "deleted": true}, nil
		})
		ctx, err := c.ExpectDelete(context.Background(), "id-1", heads)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ProjectDelete(ctx, "p", "p", "jighub"); err != nil {
			t.Fatal(err)
		}
		var id, want any
		if name == "con la capacidad" {
			id, want = "id-1", map[string]any{"principal": float64(7), "v1": float64(3)}
		}
		if got["expect_project_id"] != id || !reflect.DeepEqual(got["expect_head"], want) || got["force_pending"] != nil {
			t.Errorf("%s: argumentos %v", name, got)
		}
	}
}

// Si no se puede preguntar qué entiende jigd, o lo entiende y no se sabe el id, es un error: quien llama no borra.
func TestExpectDeleteAnteLaDudaEsError(t *testing.T) {
	heads := map[string]uint64{"principal": 1}
	mudo := fakeJigd(t, func(string, map[string]any) (any, *Error) { return nil, &Error{Code: "Busy"} })
	if _, err := mudo.ExpectDelete(context.Background(), "id-1", heads); err == nil {
		t.Error("sin ping debía fallar")
	}
	sinID := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		return map[string]any{"pid": 1, "capabilities": []string{CapDeleteExpectHead}}, nil
	})
	if _, err := sinID.ExpectDelete(context.Background(), "", heads); err == nil {
		t.Error("sin id debía fallar")
	}
}

func TestDeleteRefusal(t *testing.T) {
	for _, c := range []struct{ code, details, want string }{
		{"Conflict", `{"reason":"head_moved","expected":{"principal":1},"actual":{"principal":2}}`, "head_moved"},
		{"Conflict", `{"reason":"pending","lands":{"principal":1},"approvals":["principal:A1"]}`, "pending"},
		{"InvalidArgument", `{"reason":"expect_head_needs_every_trunk","trunks":["principal","v1"]}`, "expect_head_needs_every_trunk"},
		{"Conflict", `{"reason":"busy_folders","folders":["a"]}`, ""},
		{"InvalidArgument", `{"reason":"confirm_required"}`, ""},
		{"ProjectMismatch", `{"expected":"a","actual":null}`, "project_mismatch"},
		{"Busy", ``, ""},
	} {
		if got := DeleteRefusal(&Error{Op: "project_delete", Code: c.code, Details: json.RawMessage(c.details)}); got != c.want {
			t.Errorf("%s %s: %q, se esperaba %q", c.code, c.details, got, c.want)
		}
	}
}

// El borrado que confirma un dueño lleva solo `expect_project_id`, detrás de su capacidad; sin id no hay borrado.
func TestExpectProjectSoloElID(t *testing.T) {
	for name, caps := range map[string][]string{"con la capacidad": {CapExpectProjectID, CapDeleteExpectHead}, "sin ella": {CapRevert}} {
		var got map[string]any
		c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			if op == "ping" {
				return map[string]any{"pid": 1, "capabilities": caps}, nil
			}
			got = args
			return map[string]any{"project": "p", "deleted": true}, nil
		})
		var want any
		if name == "con la capacidad" {
			want = "id-1"
			if _, err := c.ExpectProject(context.Background(), ""); !errors.Is(err, ErrNoExpectedID) {
				t.Errorf("sin id: %v", err)
			}
		}
		ctx, err := c.ExpectProject(context.Background(), "id-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ProjectDelete(ctx, "p", "p", "ana"); err != nil {
			t.Fatal(err)
		}
		if _, heads := got["expect_head"]; got["expect_project_id"] != want || heads {
			t.Errorf("%s: argumentos %v", name, got)
		}
	}
}

func TestExpectedGone(t *testing.T) {
	for details, want := range map[string]bool{`{"expected":"a","actual":null}`: true, `{"expected":"a","actual":"b"}`: false, `{"expected":"a"}`: false, ``: false} {
		if got := ExpectedGone(&Error{Op: "project_delete", Code: "ProjectMismatch", Details: json.RawMessage(details)}); got != want {
			t.Errorf("%q: %v", details, got)
		}
	}
}
