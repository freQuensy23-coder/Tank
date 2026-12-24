package compute_test

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
)

func TestNewNeedsEveryDependency(t *testing.T) {
	if set, err := compute.New(compute.Deps{}); set != nil || err == nil || err.Error() != "compute: every dependency is required" {
		t.Fatal(set, err)
	}
}
