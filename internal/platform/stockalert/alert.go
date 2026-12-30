// Package stockalert evaluates inventory alert rules inside inventory-writing
// transactions and emits outbox events on state transitions.
package stockalert

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

const (
	AlertTypeLow  = "low"
	AlertTypeHigh = "high"

	StatusActive   = "active"
	StatusResolved = "resolved"

	EventTriggered = "inventory.stock_alert.triggered"
	EventResolved  = "inventory.stock_alert.resolved"

	aggregateType = "inventory_alert"
)

// Threshold describes the low and optional high thresholds of one alert rule.
type Threshold struct {
	MinQty decimal.Decimal
	MaxQty *decimal.Decimal
}

// Condition returns which alert directions are currently breached.
func Condition(threshold Threshold, available decimal.Decimal) (low, high bool) {
	low = threshold.MinQty.IsPositive() && available.LessThan(threshold.MinQty)
	high = threshold.MaxQty != nil && available.GreaterThan(*threshold.MaxQty)
	return low, high
}

func canonicalUUID(value string) string {
	parsed, err := uuid.Parse(value)
	if err != nil {
		return value
	}
	return parsed.String()
}

func materialLockKey(tenantID, warehouseID, materialID string) string {
	return "stockalert:" + canonicalUUID(tenantID) + ":" +
		canonicalUUID(warehouseID) + ":" + canonicalUUID(materialID)
}

// LockMaterial serializes alert evaluation and rule upserts for one
// warehouse/material pair inside the caller's transaction. Inventory writers
// call Evaluate after mutating balances; rule saves take the same lock before
// upserting, so a rule change and a concurrent stock movement cannot both miss
// each other's uncommitted state.
func LockMaterial(ctx context.Context, tx pgx.Tx, tenantID, warehouseID, materialID string) error {
	key := materialLockKey(tenantID, warehouseID, materialID)
	var locked int
	if err := tx.QueryRow(ctx, `
		SELECT 1 FROM (SELECT pg_advisory_xact_lock(hashtextextended($1, 0))) AS lock`,
		key).Scan(&locked); err != nil {
		return fmt.Errorf("lock stock alert material: %w", err)
	}
	return nil
}

type ruleRow struct {
	id     string
	minQty decimal.Decimal
	maxQty *decimal.Decimal
	active bool
	rawMax *string
}

// Evaluate checks all alert rules for the given warehouse and materials against
// current inventory balances, creating, updating, or resolving alerts and
// appending outbox events on transitions. It must run inside the same
// transaction as the inventory change so alert state stays consistent.
func Evaluate(ctx context.Context, tx pgx.Tx, tenantID, warehouseID string, materialIDs []string) error {
	if tenantID == "" || warehouseID == "" || len(materialIDs) == 0 {
		return nil
	}
	materials := uniqueSorted(materialIDs)
	for _, materialID := range materials {
		if err := LockMaterial(ctx, tx, tenantID, warehouseID, materialID); err != nil {
			return err
		}
	}
	for _, materialID := range materials {
		if err := evaluateMaterial(ctx, tx, tenantID, warehouseID, materialID); err != nil {
			return err
		}
	}
	return nil
}

func evaluateMaterial(ctx context.Context, tx pgx.Tx, tenantID, warehouseID, materialID string) error {
	var availableRaw string
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE((
			SELECT available::text FROM erp.inventory_balances
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
		), '0')`, tenantID, warehouseID, materialID).Scan(&availableRaw); err != nil {
		return fmt.Errorf("load alert balance: %w", err)
	}
	available := decimal.RequireFromString(availableRaw)

	rows, err := tx.Query(ctx, `
		SELECT id::text, min_qty::text, max_qty::text, active
		FROM erp.inventory_alert_rules
		WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
		ORDER BY id
		FOR UPDATE`, tenantID, warehouseID, materialID)
	if err != nil {
		return fmt.Errorf("load alert rules: %w", err)
	}
	rules := make([]ruleRow, 0)
	for rows.Next() {
		var rule ruleRow
		var minRaw string
		if err := rows.Scan(&rule.id, &minRaw, &rule.rawMax, &rule.active); err != nil {
			rows.Close()
			return fmt.Errorf("scan alert rule: %w", err)
		}
		rule.minQty = decimal.RequireFromString(minRaw)
		if rule.rawMax != nil {
			parsed := decimal.RequireFromString(*rule.rawMax)
			rule.maxQty = &parsed
		}
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate alert rules: %w", err)
	}
	rows.Close()

	for _, rule := range rules {
		if err := evaluateRule(ctx, tx, tenantID, warehouseID, materialID, rule, available); err != nil {
			return err
		}
	}
	return nil
}

func evaluateRule(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, warehouseID, materialID string,
	rule ruleRow,
	available decimal.Decimal,
) error {
	active := map[string]string{}
	rows, err := tx.Query(ctx, `
		SELECT id::text, alert_type
		FROM erp.inventory_stock_alerts
		WHERE tenant_id = $1 AND rule_id = $2 AND status = 'active'
		ORDER BY alert_type
		FOR UPDATE`, tenantID, rule.id)
	if err != nil {
		return fmt.Errorf("load active stock alerts: %w", err)
	}
	for rows.Next() {
		var id, alertType string
		if err := rows.Scan(&id, &alertType); err != nil {
			rows.Close()
			return fmt.Errorf("scan active stock alert: %w", err)
		}
		active[alertType] = id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate active stock alerts: %w", err)
	}
	rows.Close()

	lowDesired, highDesired := false, false
	if rule.active {
		lowDesired, highDesired = Condition(Threshold{MinQty: rule.minQty, MaxQty: rule.maxQty}, available)
	}
	desired := map[string]bool{
		AlertTypeLow:  lowDesired,
		AlertTypeHigh: highDesired,
	}
	for _, alertType := range []string{AlertTypeLow, AlertTypeHigh} {
		threshold := rule.minQty
		if alertType == AlertTypeHigh && rule.maxQty != nil {
			threshold = *rule.maxQty
		}
		activeID := active[alertType]
		switch {
		case desired[alertType] && activeID != "":
			if _, err := tx.Exec(ctx, `
				UPDATE erp.inventory_stock_alerts
				SET available_qty = $3, updated_at = now()
				WHERE tenant_id = $1 AND id = $2`,
				tenantID, activeID, available.String()); err != nil {
				return fmt.Errorf("update stock alert: %w", err)
			}
		case desired[alertType] && activeID == "":
			alertID := uuid.NewString()
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_stock_alerts (
					id, tenant_id, rule_id, warehouse_id, material_id,
					alert_type, status, available_qty
				) VALUES ($1,$2,$3,$4,$5,$6,'active',$7)`,
				alertID, tenantID, rule.id, warehouseID, materialID, alertType, available.String()); err != nil {
				return fmt.Errorf("insert stock alert: %w", err)
			}
			if err := appendOutbox(ctx, tx, tenantID, alertID, EventTriggered, map[string]any{
				"alert_id":      alertID,
				"rule_id":       rule.id,
				"warehouse_id":  warehouseID,
				"material_id":   materialID,
				"alert_type":    alertType,
				"status":        StatusActive,
				"available_qty": available.StringFixed(6),
				"threshold":     threshold.StringFixed(6),
			}); err != nil {
				return err
			}
		case !desired[alertType] && activeID != "":
			if _, err := tx.Exec(ctx, `
				UPDATE erp.inventory_stock_alerts
				SET status = 'resolved', resolved_at = now(),
				    available_qty = $3, updated_at = now()
				WHERE tenant_id = $1 AND id = $2`,
				tenantID, activeID, available.String()); err != nil {
				return fmt.Errorf("resolve stock alert: %w", err)
			}
			var thresholdValue any = threshold.StringFixed(6)
			if alertType == AlertTypeHigh && rule.maxQty == nil {
				// The rule no longer has a high threshold (cleared by an update).
				thresholdValue = nil
			}
			if err := appendOutbox(ctx, tx, tenantID, activeID, EventResolved, map[string]any{
				"alert_id":      activeID,
				"rule_id":       rule.id,
				"warehouse_id":  warehouseID,
				"material_id":   materialID,
				"alert_type":    alertType,
				"status":        StatusResolved,
				"available_qty": available.StringFixed(6),
				"threshold":     thresholdValue,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func appendOutbox(ctx context.Context, tx pgx.Tx, tenantID, aggregateID, eventType string, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode stock alert event: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO erp.outbox_events (
			id, tenant_id, aggregate_type, aggregate_id, event_type, payload
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb)`,
		uuid.NewString(), tenantID, aggregateType, aggregateID, eventType, string(encoded)); err != nil {
		return fmt.Errorf("insert stock alert outbox event: %w", err)
	}
	return nil
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
