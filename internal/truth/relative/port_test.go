package relative

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func given(low, lower, upper, high float64) quantiles { return quantiles{&low, &lower, &upper, &high} }

func show(p *string) string {
	if p == nil {
		return "null"
	}
	return *p
}

func TestPort_test_repricing_and_baseline_context(t *testing.T) {
	event, day := given(-0.03, 0, 0.02, 0.04), given(-0.04, 0, 0.02, 0.046)
	for _, c := range []struct {
		value *float64
		event quantiles
		sign  int
		want  string
	}{
		{model.Ptr(0.23), event, 1, Heavy},
		{model.Ptr(0.01), event, 1, Unpriced},
		{model.Ptr(0.03), event, 1, Early},
		{model.Ptr(0.045), event, 1, Substantial},
		{model.Ptr(-0.04), event, 1, Negative},
		{model.Ptr(-0.01), event, -1, Unpriced},
		{model.Ptr(0.03), event, -1, Early},
		{model.Ptr(0.035), given(-0.03, -0.02, 0, 0.03), -1, Substantial},
		{nil, event, 1, "null"},
		{model.Ptr(0.01), quantiles{}, 1, "null"},
	} {
		if got := show(band(c.value, c.event, day, c.sign)); got != c.want {
			t.Errorf("%v with sign %d: %s, want %s", c.value, c.sign, got, c.want)
		}
	}
	low, lower, wild := model.Ptr(-0.0301), model.Ptr(-0.0085), model.Ptr(0.005)
	for _, c := range []struct {
		moved, volatility float64
		low, lower        *float64
		want              string
	}{
		{-0.0325, 0.0045, low, lower, Stress}, {-0.01, 0.004, low, lower, Headwind},
		{0.01, 0.004, low, lower, NeutralMarket}, {0.01, 0.0051, low, lower, Stress}, {0.01, 0.004, nil, nil, "null"},
	} {
		if got := show(marketContext(&c.moved, &c.volatility, c.low, c.lower, wild)); got != c.want {
			t.Errorf("%v and %v: %s, want %s", c.moved, c.volatility, got, c.want)
		}
	}
}

func TestPort_test_degenerate_float_history_range_is_unavailable(t *testing.T) {
	noise := given(-2.2e-17, 0, 0, 1.4e-16)
	if got := band(model.Ptr(0.000272), noise, noise, 1); got != nil {
		t.Errorf("band %s", *got)
	}
}

func TestPort_test_real_f08_heavy_repricing_from_the_retained_measurements(t *testing.T) {
	day := given(-0.035189448776182436, 0, 0, 0.04588714177623336)
	if got := show(band(model.Ptr(0.2263404176218651), given(-0.03, 0, 0.02, 0.05), day, 1)); got != Heavy {
		t.Error(got)
	}
}

func TestPort_test_real_f16_baseline_stress_is_exposed(t *testing.T) {
	moved, volatility := model.Ptr(-0.032545671269177845), model.Ptr(0.004502394888021001)
	low, lower, wild := model.Ptr(-0.030146371639167335), model.Ptr(-0.008503497203902227), model.Ptr(0.009694812782976922)
	if got := show(marketContext(moved, volatility, low, lower, wild)); got != Stress {
		t.Error(got)
	}
}
