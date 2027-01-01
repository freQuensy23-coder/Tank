package cli

import (
	"context"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/serve"
)

const (
	databaseTotal   = 3 * time.Second
	databaseConnect = 2 * time.Second
	serviceTotal    = 10 * time.Second
	sandboxTotal    = 2 * time.Minute
	insideTotal     = 20 * time.Second
	insidePostgres  = `psql "$TANK_DB_URL" -v ON_ERROR_STOP=1 -Atc 'SELECT count(*) FROM (SELECT 1 FROM items LIMIT 1) one'`
	insideMarket    = `python3 - <<'PY'
import os, urllib.parse, httpx
password = urllib.parse.unquote(urllib.parse.urlsplit(os.environ["TANK_DB_URL"]).password)
answer = httpx.post("http://clickhouse:8123", content="SELECT sum_sq_qty FROM mkt.flow_bars_1m LIMIT 0",
                    headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password}, timeout=10)
answer.raise_for_status()
PY`
)

var contact = regexp.MustCompile(`^TankV0/1\.0 \([A-Za-z0-9_.+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\)$`)

type diagnosis struct {
	ready  bool
	checks []any
}

func (d *diagnosis) add(name string, ok bool) {
	d.ready = d.ready && ok
	d.checks = append(d.checks, record.Object{{Key: "check", Value: name}, {Key: "ok", Value: ok}})
}

func (d *diagnosis) try(name string, err error) bool {
	if err == nil {
		d.add(name, true)
		return true
	}
	d.ready = false
	d.checks = append(d.checks, record.Object{
		{Key: "check", Value: name}, {Key: "ok", Value: false}, {Key: "reason", Value: fault.KindOf(err)},
	})
	return false
}

func configured(value string) bool {
	upper := strings.ToUpper(value)
	for _, word := range []string{"REPLACE_", "NOT CONFIGURED", "UNVERSIONED"} {
		if strings.Contains(upper, word) {
			return false
		}
	}
	return value != ""
}

func (p *program) doctor() *cobra.Command {
	return command("doctor", "Read-only configuration and bounded service readiness diagnosis.", func(ctx context.Context, _ []string) error {
		a, err := p.load()
		if err != nil {
			return err
		}
		defer a.Close()
		d := &diagnosis{ready: true}
		d.settings(a)
		d.database(ctx, a)
		d.market(ctx, a)
		d.capture(ctx, a)
		d.sandbox(ctx, a)
		if err := p.print(record.Object{{Key: "ready", Value: d.ready}, {Key: "checks", Value: d.checks}}); err != nil {
			return err
		}
		if !d.ready {
			return errNotReady
		}
		return nil
	})
}

func (d *diagnosis) settings(a *app.App) {
	for _, name := range []string{"sources", "delivery", "registry", "semantics", "dependency_map", "thresholds", "agent"} {
		_, err := a.Gen.YAML(name)
		if d.try(name+"_syntax", err) && name == "thresholds" {
			d.add("calibration", serve.Calibrated(a.Gen))
		}
	}
	d.try("registry_rows", config.ValidateRegistry(a.Gen))
	s := a.Gen.Settings()
	for _, one := range [][2]string{
		{"foundry_api_key", s.FoundryAPIKey.Reveal()},
		{"codex_gateway_key", s.GatewayKey.Reveal()},
		{"etherscan_api_key", s.EtherscanAPIKey.Reveal()},
		{"firecrawl_api_key", s.FirecrawlAPIKey.Reveal()},
		{"telegram_token", s.TelegramToken.Reveal()},
		{"telegram_alerts_chat", s.TelegramAlertsChat},
		{"telegram_ops_chat", s.TelegramOpsChat},
	} {
		d.add(one[0], configured(one[1]))
	}
	if strings.TrimSpace(s.CodexUpstreamURL) != "" {
		d.add("codex_upstream_key", configured(s.CodexUpstreamKey.Reveal()))
	} else {
		info, err := os.Stat(s.CodexAuthPath)
		d.add("codex_auth_file_present", err == nil && info.Mode().IsRegular())
	}
	if strings.TrimSpace(s.XListID) != "" {
		d.add("x_list_id", configured(s.XListID))
		d.add("x_auth_token", configured(s.XAuthToken.Reveal()))
		d.add("x_ct0", configured(s.XCSRFToken.Reveal()))
	} else {
		d.add("apify_api_token", configured(s.ApifyAPIToken.Reveal()))
	}
	d.add("user_agent_contact", contact.MatchString(s.UserAgent))
}

func (d *diagnosis) database(ctx context.Context, a *app.App) {
	ctx, cancel := context.WithTimeout(ctx, databaseTotal)
	defer cancel()
	var found bool
	err := func() error {
		settings, err := pgx.ParseConfig(a.Gen.Settings().DatabaseURL.Reveal())
		if err != nil {
			return err
		}
		settings.ConnectTimeout = databaseConnect
		connection, err := pgx.ConnectConfig(ctx, settings)
		if err != nil {
			return err
		}
		defer func() { _ = connection.Close(ctx) }()
		return connection.QueryRow(ctx, "SELECT to_regclass('tank.items') IS NOT NULL").Scan(&found)
	}()
	if d.try("database", err) {
		d.add("schema", found)
	}
}

func (d *diagnosis) market(ctx context.Context, a *app.App) {
	ctx, cancel := context.WithTimeout(ctx, serviceTotal)
	defer cancel()
	err := a.OpenClickHouse()
	if err == nil {
		_, err = a.ClickHouse.Rows(ctx, "SELECT 1 AS one", nil)
	}
	if d.try("clickhouse", err) {
		d.try("clickhouse_schema", marketdb.Check(ctx, a.ClickHouse, a.ClickHouse.Database()))
	}
}

func (d *diagnosis) capture(ctx context.Context, a *app.App) {
	ctx, cancel := context.WithTimeout(ctx, serviceTotal)
	defer cancel()
	client, err := a.CaptureClient()
	if err != nil {
		d.try("capture", err)
		return
	}
	_, answered := client.Streams(ctx)
	d.add("capture", answered)
}

func (d *diagnosis) sandbox(ctx context.Context, a *app.App) {
	ctx, cancel := context.WithTimeout(ctx, sandboxTotal)
	defer cancel()
	boxes, err := a.Sandbox()
	if err != nil {
		d.try("sandbox", err)
		return
	}
	defer func() { _ = boxes.Close(ctx) }()
	if !d.try("sandbox", boxes.Ready(ctx)) {
		return
	}
	id := a.IDs.NewID("doctor")
	defer func() { _ = boxes.Remove(context.WithoutCancel(ctx), id) }()
	box, err := boxes.Open(ctx, id, contracts.SessionFiles{})
	if !d.try("sandbox_start", err) {
		return
	}
	for _, one := range [][2]string{{"sandbox_database", insidePostgres}, {"sandbox_clickhouse", insideMarket}} {
		result, err := box.Exec(ctx, one[1], insideTotal)
		if err != nil {
			d.try(one[0], err)
			continue
		}
		d.add(one[0], result.ExitCode == 0 && !result.TimedOut)
	}
}
