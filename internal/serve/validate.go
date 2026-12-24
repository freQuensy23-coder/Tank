package serve

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

func Validate(gen *config.Generation) error {
	for _, name := range []string{"sources", "registry", "semantics", "dependency_map", "thresholds"} {
		if _, err := gen.YAML(name); err != nil {
			return err
		}
	}
	settings := gen.Settings()
	var missing []string
	for _, required := range [][2]string{
		{"database_url", settings.DatabaseURL.Reveal()},
		{"clickhouse_url", settings.ClickHouseURL},
		{"telegram_token", settings.TelegramToken.Reveal()},
		{"telegram_alerts_chat", settings.TelegramAlertsChat},
		{"telegram_ops_chat", settings.TelegramOpsChat},
	} {
		if required[1] == "" {
			missing = append(missing, required[0])
		}
	}
	if len(missing) > 0 {
		return fault.Value("Missing required service settings: %s", strings.Join(missing, ", "))
	}
	if !Calibrated(gen) {
		return fault.Value("Filter and routing cutoffs require calibration before live service startup")
	}
	return config.ValidateRegistry(gen)
}

func Calibrated(gen *config.Generation) bool {
	thresholds := gen.Thresholds()
	return thresholds["filter_cutoff"] != nil && thresholds["routing_cutoff"] != nil
}
