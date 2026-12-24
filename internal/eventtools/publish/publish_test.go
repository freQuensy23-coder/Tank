package publish_test

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish"
)

func TestNewNeedsEveryDependency(t *testing.T) {
	if set, err := publish.New(publish.Deps{}); set != nil || err == nil || err.Error() != "publish: every dependency is required" {
		t.Fatal(set, err)
	}
}
