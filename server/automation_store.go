package main

import (
	"context"
	"errors"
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
	Demo        bool            `json:"demo,omitempty"`
	Created     time.Time       `json:"created"`
	Snapshot    handoffSnapshot `json:"-"`
}

type handoffGroup struct {
	Category string `json:"category"`
	Code     string `json:"code"`
	Count    int    `json:"count"`
}

const ruleColumns = "version, rate, minutes, unknown_type"

func readOvenRule(row rowScanner) (*OvenRule, error) {
	var rule OvenRule
	err := row.Scan(&rule.Version, &rule.Rate, &rule.Minutes, &rule.UnknownType)
	if errors.Is(err, notFound) {
		return nil, nil
	}
	return &rule, err
}

func (s *Store) activeOvenRule(ctx context.Context) (*OvenRule, error) {
	return readOvenRule(s.db.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='active'"))
}

type intakeCatalog struct {
	Service Service   `json:"service"`
	Rule    *OvenRule `json:"rule"`
}

func (s *Store) intakeCatalog(ctx context.Context, id string) (intakeCatalog, error) {
	return readJSON[intakeCatalog](s.db.QueryRow(ctx, `SELECT jsonb_build_object('service',config,
		'rule', (SELECT jsonb_build_object('version',version,'rate',rate,'minutes',minutes,'unknownType',unknown_type)
		FROM automation_rules WHERE status='active' AND $1='cleaning'))
		FROM services WHERE id=$1`, id))
}

func (s *Store) saveOvenDraft(ctx context.Context, expected int64, rule OvenRule) (*OvenRule, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockedTariff(ctx, tx); err != nil {
		return nil, err
	}
	current, err := readOvenRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft'"))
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
	result, err := readOvenRule(tx.QueryRow(ctx, "INSERT INTO automation_rules (status,rate,minutes,unknown_type) VALUES ('draft',$1,$2,$3) RETURNING "+ruleColumns,
		rule.Rate, rule.Minutes, rule.UnknownType))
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
	if snapshot.Draft.Oven != nil && snapshot.Draft.Oven.Evidence != "" {
		evidence = snapshot.Draft.Oven.Evidence
	}
	_, err := tx.Exec(ctx, `INSERT INTO automation_handoffs (lead_id, chat_version, category, code, evidence, snapshot, demo)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, id, version, snapshot.Cause.Category, snapshot.Cause.Code, evidence, snapshot, demo)
	return err
}

func (s *Store) handoffGroups(ctx context.Context) ([]handoffGroup, error) {
	rows, err := s.db.Query(ctx, `SELECT category, code, count(DISTINCT lead_id)
		FROM automation_handoffs GROUP BY category,code ORDER BY count(DISTINCT lead_id) DESC,category,code LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []handoffGroup{}
	for rows.Next() {
		var group handoffGroup
		if err := rows.Scan(&group.Category, &group.Code, &group.Count); err != nil {
			return nil, err
		}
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
		examples = append(examples, example)
	}
	return examples, rows.Err()
}

func (s *Store) publishOvenRule(ctx context.Context, version int64, replayID, actor string) (*OvenRule, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	service, err := lockedTariff(ctx, tx)
	if err != nil {
		return nil, err
	}
	active, err := readOvenRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='active'"))
	if err != nil {
		return nil, err
	}
	if active != nil && active.Version == version {
		return active, tx.Commit(ctx)
	}
	draft, err := readOvenRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft'"))
	if err != nil {
		return nil, err
	}
	if draft == nil || draft.Version != version {
		return nil, conflict
	}
	var checked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM automation_replays
		WHERE id=$1 AND rule_version=$2 AND active_version=$3 AND tariff_version=$4)`,
		replayID, version, ruleVersion(active), service.Version).Scan(&checked); err != nil {
		return nil, err
	}
	if !checked {
		return nil, conflict
	}
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET status='archived' WHERE status='active'"); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET status='active', published_at=now(), published_by=$2, published_replay=$3 WHERE version=$1",
		version, actor, replayID); err != nil {
		return nil, err
	}
	return draft, tx.Commit(ctx)
}
