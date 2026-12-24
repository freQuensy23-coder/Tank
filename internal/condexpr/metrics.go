package condexpr

func SupportedMetrics() []string {
	return []string{
		"dc.class",
		"deriv.funding_vs_normal",
		"deriv.native_oi_chg_pct",
		"deriv.native_oi_vs_normal",
		"deriv.oi_class",
		"event.contradiction_fatal",
		"event.state",
		"liq.depth_p1_vs_pre",
		"liq.spread_ratio",
		"mt.divergence_state",
		"mt.move_class",
		"price.close_vs_level",
		"price.repricing_band",
		"price.vs_anchor_pct",
		"spot.classification",
		"spot.cohort.cwb_buy",
		"spot.cohort.cwb_sell",
		"spot.cohort.direction",
	}
}

func Categorical(metric string) bool {
	switch metric {
	case "event.state",
		"event.contradiction_fatal",
		"milestone.outcome",
		"spot.cohort.direction",
		"spot.classification",
		"deriv.native_oi_vs_normal",
		"deriv.oi_class",
		"deriv.funding_vs_normal",
		"mt.move_class",
		"mt.divergence_state",
		"dc.class",
		"price.repricing_band":
		return true
	}
	return false
}
