package mcpsrv

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Una herramienta que entra en pánico contesta error interno, se cuenta, y el proceso y la sesión siguen.
func TestPanicInToolIsRecovered(t *testing.T) {
	ctx := context.Background()
	srv := newServer(&mcp.Implementation{Name: "prueba", Version: "1"}, nil)
	add(srv, "rompe", "Rompe", "entra en pánico", true, func(context.Context, struct{}) (string, error) {
		var m map[string]int
		m["x"] = 1
		return "", nil
	})
	add(srv, "vive", "Vive", "contesta", true, func(context.Context, struct{}) (string, error) { return "sigo", nil })
	at, bt := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "cliente", Version: "1"}, nil).Connect(ctx, bt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "rompe"})
	if err == nil || !strings.Contains(err.Error(), "Algo se rompió") {
		t.Fatalf("esperaba error interno: %v %+v", err, res)
	}
	if strings.Contains(err.Error(), "nil map") {
		t.Errorf("el detalle del pánico no sale fuera: %v", err)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "vive"})
	if err != nil || res.IsError || res.Content[0].(*mcp.TextContent).Text != "sigo" {
		t.Fatalf("la sesión debía seguir: %v %+v", err, res)
	}
	var out strings.Builder
	Panics.WriteMetrics(&out)
	if !strings.Contains(out.String(), `jighub_mcp_panics_total{method="tools/call"} 1`) {
		t.Errorf("sin contar:\n%s", out.String())
	}
}
