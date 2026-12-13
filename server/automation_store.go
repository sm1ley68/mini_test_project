package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type handoffSnapshot struct {
	Draft          Analysis     `json:"draft"`
	Cause          handoffCause `json:"cause"`
	WindowResolved bool         `json:"windowResolved"`
}

type handoffExample struct {
	LeadID      string          `json:"leadId"`
	Number      int64           `json:"number"`
	ChatVersion int             `json:"chatVersion"`
	Text        string          `json:"text"`
	Evidence    string          `json:"evidence"`
	Reason      string          `json:"reason"`
	Tariff      int             `json:"tariff"`
	Oven        *OvenWork       `json:"oven,omitempty"`
	Extra       *ExtraWork      `json:"extra,omitempty"`
	Demo        bool            `json:"demo,omitempty"`
	Created     time.Time       `json:"created"`
	Snapshot    handoffSnapshot `json:"-"`
}

type handoffGroup struct {
	Category string `json:"category"`
	Code     string `json:"code"`
	Count    int    `json:"count"`
	Label    string `json:"label,omitempty"`
	Editable bool   `json:"editable"`
}

const ruleColumns = "version, rate, minutes, unknown_type, work_code, config"

func readPricingRule(row rowScanner) (*PricingRule, error) {
	var rule PricingRule
	var raw []byte
	err := row.Scan(&rule.Version, &rule.Rate, &rule.Minutes, &rule.UnknownType, &rule.Code, &raw)
	if errors.Is(err, notFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		legacy := legacyOvenRule(rule.Version, rule.Rate, rule.Minutes, rule.UnknownType)
		return &legacy, nil
	}
	version := rule.Version
	if err := json.Unmarshal(raw, &rule); err != nil {
		return nil, err
	}
	rule.Version = version
	return &rule, nil
}

func activeWorkRules(ctx context.Context, db queryDB) (map[string]PricingRule, error) {
	rows, err := db.Query(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='active'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := map[string]PricingRule{}
	for rows.Next() {
		rule, err := readPricingRule(rows)
		if err != nil {
			return nil, err
		}
		rules[rule.Code] = *rule
	}
	return rules, rows.Err()
}

func catalogSignature(rules map[string]PricingRule) string {
	keys := make([]string, 0, len(rules))
	for code := range rules {
		keys = append(keys, code)
	}
	sort.Strings(keys)
	var signature strings.Builder
	for _, code := range keys {
		fmt.Fprintf(&signature, "%s:%d;", code, rules[code].Version)
	}
	return signature.String()
}

type intakeCatalog struct {
	Service Service
	Rules   map[string]PricingRule
}

func (s *Store) intakeCatalog(ctx context.Context, id string) (intakeCatalog, error) {
	if id != "cleaning" {
		service, err := s.service(ctx, id)
		return intakeCatalog{Service: service}, err
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return intakeCatalog{}, err
	}
	defer tx.Rollback(ctx)
	service, err := readJSON[Service](tx.QueryRow(ctx, "SELECT config FROM services WHERE id=$1", id))
	if err != nil {
		return intakeCatalog{}, err
	}
	rules, err := activeWorkRules(ctx, tx)
	if err != nil {
		return intakeCatalog{}, err
	}
	return intakeCatalog{Service: service, Rules: rules}, tx.Commit(ctx)
}

func (s *Store) saveWorkDraft(ctx context.Context, expected int64, rule PricingRule) (*PricingRule, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockedTariff(ctx, tx); err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM automation_handoffs WHERE category='missing_rate' AND code=$1)", rule.Code).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, notFound
	}
	current, err := readPricingRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft' AND work_code=$1", rule.Code))
	if err != nil {
		return nil, err
	}
	if ruleVersion(current) != expected {
		return nil, conflict
	}
	if current != nil {
		if _, err := tx.Exec(ctx, "UPDATE automation_rules SET status='superseded' WHERE version=$1", current.Version); err != nil {
			return nil, err
		}
	}
	rule.Version = 0
	result, err := readPricingRule(tx.QueryRow(ctx, "INSERT INTO automation_rules (status,rate,minutes,unknown_type,work_code,config) VALUES ('draft',$1,$2,$3,$4,$5) RETURNING "+ruleColumns,
		rule.Rate, rule.Minutes, rule.UnknownType, rule.Code, rule))
	if err != nil {
		return nil, err
	}
	return result, tx.Commit(ctx)
}

func lockedTariff(ctx context.Context, tx pgx.Tx) (Service, error) {
	return readJSON[Service](tx.QueryRow(ctx, "SELECT config FROM services WHERE id='cleaning' FOR UPDATE"))
}

func ruleVersion(rule *OvenRule) int64 {
	if rule == nil {
		return 0
	}
	return rule.Version
}

func insertHandoff(ctx context.Context, tx pgx.Tx, id string, version int, snapshot handoffSnapshot, demo bool) error {
	evidence := snapshot.Draft.Text
	if snapshot.Cause.Evidence != "" {
		evidence = snapshot.Cause.Evidence
	} else if snapshot.Draft.Oven != nil && snapshot.Draft.Oven.Evidence != "" {
		evidence = snapshot.Draft.Oven.Evidence
	}
	_, err := tx.Exec(ctx, `INSERT INTO automation_handoffs (lead_id, chat_version, category, code, evidence, snapshot, demo)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, id, version, snapshot.Cause.Category, snapshot.Cause.Code, evidence, snapshot, demo)
	return err
}

func (s *Store) handoffGroups(ctx context.Context) ([]handoffGroup, error) {
	rows, err := s.db.Query(ctx, `SELECT category, code, count(DISTINCT lead_id), COALESCE(max(snapshot #>> '{cause,label}'), '')
		FROM automation_handoffs GROUP BY category,code ORDER BY count(DISTINCT lead_id) DESC,category,code LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []handoffGroup{}
	for rows.Next() {
		var group handoffGroup
		if err := rows.Scan(&group.Category, &group.Code, &group.Count, &group.Label); err != nil {
			return nil, err
		}
		group.Editable = group.Category == "missing_rate" && editableWorkCode(group.Code)
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func handoffExamples(ctx context.Context, db queryDB, category, code string, limit int) ([]handoffExample, error) {
	rows, err := db.Query(ctx, `SELECT h.lead_id::text,l.number,h.chat_version,h.evidence,h.snapshot,h.demo,h.created_at
		FROM (
			SELECT DISTINCT ON (lead_id) * FROM automation_handoffs WHERE category=$1 AND code=$2
			ORDER BY lead_id,chat_version DESC
		) h JOIN leads l ON l.id=h.lead_id ORDER BY h.created_at DESC,l.number DESC LIMIT $3`, category, code, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	examples := []handoffExample{}
	for rows.Next() {
		var example handoffExample
		if err := rows.Scan(&example.LeadID, &example.Number, &example.ChatVersion, &example.Evidence, &example.Snapshot, &example.Demo, &example.Created); err != nil {
			return nil, err
		}
		example.Text, example.Reason = example.Snapshot.Draft.Text, example.Snapshot.Cause.Reason
		example.Tariff, example.Oven = example.Snapshot.Draft.Service.Version, example.Snapshot.Draft.Oven
		for _, work := range example.Snapshot.Draft.extraWorks() {
			if work.Code == code || work.Evidence == example.Evidence {
				example.Extra = &work
				break
			}
		}
		examples = append(examples, example)
	}
	return examples, rows.Err()
}

func (s *Store) publishWorkRule(ctx context.Context, version int64, replayID, actor string) (*PricingRule, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	service, err := lockedTariff(ctx, tx)
	if err != nil {
		return nil, err
	}
	rules, err := activeWorkRules(ctx, tx)
	if err != nil {
		return nil, err
	}
	draft, err := readPricingRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE version=$1 AND status IN ('draft','active')", version))
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, conflict
	}
	active := rules[draft.Code]
	if active.Version == version {
		return draft, tx.Commit(ctx)
	}
	var checked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM automation_replays
		WHERE id=$1 AND rule_version=$2 AND active_version=$3 AND tariff_version=$4 AND catalog_signature=$5)`,
		replayID, version, active.Version, service.Version, catalogSignature(rules)).Scan(&checked); err != nil {
		return nil, err
	}
	if !checked {
		return nil, conflict
	}
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET status='archived' WHERE status='active' AND work_code=$1", draft.Code); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET status='active',published_at=now(),published_by=$2,published_replay=$3 WHERE version=$1", version, actor, replayID); err != nil {
		return nil, err
	}
	return draft, tx.Commit(ctx)
}
