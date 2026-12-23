//go:build integration

package model_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var databaseTypes = map[model.ColumnType]string{
	model.Text:        "text",
	model.TextArray:   "text[]",
	model.Int:         "integer",
	model.BigInt:      "bigint",
	model.SmallInt:    "smallint",
	model.Numeric:     "numeric",
	model.Real:        "real",
	model.Bool:        "boolean",
	model.Timestamptz: "timestamp with time zone",
	model.JSONB:       "jsonb",
	model.Char:        "character",
}

func TestRegistryMatchesTheDatabase(t *testing.T) {
	pool := testkit.Postgres(t).Pool()
	for _, spec := range model.All() {
		if spec.ClickHouse {
			continue
		}
		rows, err := pool.Query(t.Context(), `
SELECT attname::text, format_type(atttypid, atttypmod), NOT attnotnull
FROM pg_attribute
WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped AND attgenerated = ''
  AND attname <> ALL (ARRAY['storage_key', 'document', 'immutable'])`, string(spec.Name))
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for rows.Next() {
			var name, kind string
			var nullable bool
			if err := rows.Scan(&name, &kind, &nullable); err != nil {
				t.Fatal(err)
			}
			found[name] = true
			i := slices.IndexFunc(spec.Columns, func(c model.Column) bool { return c.Name == name })
			if i < 0 {
				t.Errorf("%s.%s is missing in the registry", spec.Name, name)
				continue
			}
			kind, _, _ = strings.Cut(kind, "(")
			if column := spec.Columns[i]; databaseTypes[column.Type] != kind || column.Nullable != nullable {
				t.Errorf("%s.%s is %+v, the database has %s, nullable %v", spec.Name, name, column, kind, nullable)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, column := range spec.Columns {
			if !found[column.Name] {
				t.Errorf("%s.%s is missing in the database", spec.Name, column.Name)
			}
		}
	}
}

func TestEnumsMatchTheDatabaseChecks(t *testing.T) {
	pool := testkit.Postgres(t).Pool()
	literal := regexp.MustCompile(`'([A-Z_]+)'`)
	for _, check := range []struct {
		table  model.Collection
		name   string
		values []string
	}{
		{model.Calls, "valid_status", []string{model.CallOpen, model.CallClosed}},
		{model.Calls, "valid_closed_by", []string{model.ClosedByExit, model.ClosedByExpired}},
		{model.Events, "valid_freshness", []string{model.FreshnessFresh, model.FreshnessNormal, model.FreshnessMedium, model.FreshnessPoor, model.FreshnessOld, model.FreshnessStale}},
		{model.StateChanges, "valid_ladder", []string{model.LadderEvent, model.LadderIntegration}},
		{model.SourceItems, "valid_published_prec", []string{model.PublishedExact, model.PublishedBucket, model.PublishedCollectionOnly}},
		{model.SourceItems, "valid_relevance_decision", []string{model.RelevanceAlways, model.RelevanceSend, model.RelevanceSkip}},
		{model.SourceItems, "valid_route_decision", []string{model.RouteNewSession, model.RouteAdded}},
		{model.AgentSessions, "valid_status", []string{model.SessionOpen, model.SessionEnded, model.SessionFailed}},
		{model.TierTransitions, "capture_tier_transitions_tier_check", []string{model.TierHot, model.TierBase}},
		{model.ToolCalls, "valid_status", []string{model.ToolCallPending, model.ToolCallDone, model.ToolCallRefused, model.ToolCallError}},
		{model.Alerts, "valid_kind", []string{model.AlertPartial, model.AlertFull, model.AlertUpdate, model.AlertPreliminary}},
		{model.Deliveries, "valid_status", []string{model.DeliveryGenerated, model.DeliverySent, model.DeliveryFailed}},
		{model.OpsNotices, "current_notice_kind", []string{
			model.NoticeAgentStall, model.NoticeDeliveryFailed, model.NoticeEntryError, model.NoticeEntryErrors,
			model.NoticeHeartbeat, model.NoticeItemProgress, model.NoticeTokenContextProposal,
		}},
	} {
		var definition string
		err := pool.QueryRow(t.Context(), `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = to_regclass($1) AND conname = $2`,
			string(check.table), check.name).Scan(&definition)
		if err != nil {
			t.Errorf("%s %s: %v", check.table, check.name, err)
			continue
		}
		var allowed []string
		for _, match := range literal.FindAllStringSubmatch(definition, -1) {
			allowed = append(allowed, match[1])
		}
		slices.Sort(allowed)
		slices.Sort(check.values)
		if !slices.Equal(allowed, check.values) {
			t.Errorf("%s %s allows %v, the constants are %v", check.table, check.name, allowed, check.values)
		}
	}
}
