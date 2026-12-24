package xsensor_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

func TestTheRunGoesThroughTheConfiguredProxy(t *testing.T) {
	var asked []string
	proxy := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.Host)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	s, err := xsensor.New(xsensor.Deps{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Posts(testkit.Context(t), address, []string{"someone"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Errorf("answer %v", err)
	}
	if !slices.Equal(asked, []string{"CONNECT api.apify.com:443"}) {
		t.Errorf("the proxy was asked for %q", asked)
	}
}
