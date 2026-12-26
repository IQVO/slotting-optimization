package telemetry

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

func TestOTELServiceNameWins(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "from-env")
	res, err := newResource("built-in", "1")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := res.Set().Value(attribute.Key("service.name")); v.AsString() != "from-env" {
		t.Fatalf("service.name = %q", v.AsString())
	}
}
