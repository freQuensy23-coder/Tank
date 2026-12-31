package serve

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

func Validate(gen *config.Generation) error {
	return ValidateFor(gen, false)
}

func ValidateFor(gen *config.Generation, customDelivery bool) error {
	for _, name := range []string{"sources", "registry", "semantics", "dependency_map", "thresholds"} {
		if _, err := gen.YAML(name); err != nil {
			return err
		}
	}
	settings := gen.Settings()
	var missing []string
	required := [][2]string{
		{"database_url", settings.DatabaseURL.Reveal()},
		{"clickhouse_url", settings.ClickHouseURL},
	}
	if !customDelivery {
		required = append(required,
			[2]string{"telegram_token", settings.TelegramToken.Reveal()},
			[2]string{"telegram_alerts_chat", settings.TelegramAlertsChat},
			[2]string{"telegram_ops_chat", settings.TelegramOpsChat},
		)
	}
	for _, req := range required {
		if req[1] == "" {
			missing = append(missing, req[0])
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
