package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

var notFound = pgx.ErrNoRows
var conflict = errors.New("concurrent update")

type Store struct{ db *pgxpool.Pool }

func openStore(ctx context.Context, dsn string) (*Store, error) {
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err = s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62542735)"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY)"); err != nil {
		return err
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		var exists bool
		err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)", entry.Name()).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		sql, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(sql)); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1)", entry.Name()); err != nil {
			return err
		}
	}
	for _, service := range presets() {
		if _, err := tx.Exec(ctx, "INSERT INTO services VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", service.ID, service.Version, service); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type rowScanner interface{ Scan(...any) error }

type queryDB interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readJSON[T any](row rowScanner) (T, error) {
	var value T
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return value, err
	}
	err := json.Unmarshal(raw, &value)
	return value, err
}

func (s *Store) service(ctx context.Context, id string) (Service, error) {
	return readJSON[Service](s.db.QueryRow(ctx, "SELECT config FROM services WHERE id=$1", id))
}

func (s *Store) services(ctx context.Context) ([]Service, error) {
	rows, err := s.db.Query(ctx, "SELECT config FROM services ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Service, 0)
	for rows.Next() {
		service, err := readJSON[Service](rows)
		if err != nil {
			return nil, err
		}
		result = append(result, service)
	}
	return result, rows.Err()
}

func (s *Store) updateService(ctx context.Context, service Service) error {
	service.Version++
	result, err := s.db.Exec(ctx, "UPDATE services SET version=$1, config=$2 WHERE id=$3 AND version=$4",
		service.Version, service, service.ID, service.Version-1)
	if err == nil && result.RowsAffected() == 0 {
		return conflict
	}
	return err
}

func (s *Store) saveAnalysis(ctx context.Context, analysis Analysis) error {
	_, err := s.db.Exec(ctx, "INSERT INTO analyses (id, payload) VALUES ($1, $2)", analysis.ID, analysis)
	return err
}

func (s *Store) expireAnalyses(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM analyses WHERE created_at < now() - interval '24 hours'")
	return err
}

func (s *Store) analysis(ctx context.Context, id string) (Analysis, error) {
	return readJSON[Analysis](s.db.QueryRow(ctx,
		"SELECT payload FROM analyses WHERE id=$1 AND created_at >= now() - interval '24 hours'", id))
}

const leadColumns = "payload, number, version, created_at"

func readLead(row rowScanner) (Lead, error) {
	var lead Lead
	var raw []byte
	if err := row.Scan(&raw, &lead.Number, &lead.Version, &lead.Created); err != nil {
		return lead, err
	}
	// The mutable metadata lives in typed columns. The payload holds the service snapshot and details.
	number, version, created := lead.Number, lead.Version, lead.Created
	if err := json.Unmarshal(raw, &lead); err != nil {
		return lead, err
	}
	lead.Number, lead.Version, lead.Created = number, version, created
	lead.Summary = summarize(lead.Service, lead.Fields)
	lead.OrderCheck, lead.OrderPlan = nil, nil
	if lead.Order != nil {
		plan := planBudget(lead.Service, lead.Fields, lead.Order.Intent, extraLines(lead.Order.Extras, lead.Order.Oven)...)
		lead.OrderPlan = &plan
		check := lead.Order.audit()
		lead.OrderCheck = &check
	}
	return lead, nil
}

func (s *Store) lead(ctx context.Context, id string) (Lead, error) {
	return readLead(s.db.QueryRow(ctx, "SELECT "+leadColumns+" FROM leads WHERE id=$1", id))
}

func (s *Store) createLead(ctx context.Context, lead Lead) (Lead, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Lead{}, err
	}
	defer tx.Rollback(ctx)
	inserted, err := readLead(tx.QueryRow(ctx,
		"INSERT INTO leads (id,payload) VALUES ($1,$2) ON CONFLICT (id) DO NOTHING RETURNING "+leadColumns,
		lead.ID, lead))
	if errors.Is(err, notFound) {
		inserted, err = readLead(tx.QueryRow(ctx, "SELECT "+leadColumns+" FROM leads WHERE id=$1", lead.ID))
	}
	if err != nil {
		return Lead{}, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM analyses WHERE id=$1", lead.ID); err != nil {
		return Lead{}, err
	}
	return inserted, tx.Commit(ctx)
}

func (s *Store) leads(ctx context.Context) ([]Lead, error) {
	rows, err := s.db.Query(ctx, "SELECT "+leadColumns+" FROM leads ORDER BY number DESC LIMIT 200")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]Lead, 0)
	for rows.Next() {
		lead, err := readLead(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, lead)
	}
	return list, rows.Err()
}

func (s *Store) updateLead(ctx context.Context, lead Lead) (Lead, error) {
	return updateStoredLead(ctx, s.db, lead)
}

func updateStoredLead(ctx context.Context, db queryDB, lead Lead) (Lead, error) {
	lead.OrderCheck, lead.OrderPlan, lead.VisitState = nil, nil, nil
	next, err := readLead(db.QueryRow(ctx,
		"UPDATE leads SET version=version+1,payload=$1 WHERE id=$2 AND version=$3 RETURNING "+leadColumns,
		lead, lead.ID, lead.Version))
	if errors.Is(err, notFound) {
		return Lead{}, conflict
	}
	return next, err
}

func (s *Store) leadByOffer(ctx context.Context, token string) (Lead, error) {
	return readLead(s.db.QueryRow(ctx, "SELECT "+leadColumns+" FROM leads WHERE payload #>> '{order,offer,token}'=$1", token))
}

func (s *Store) walkOpenOrders(ctx context.Context, visit func(Lead)) error {
	rows, err := s.db.Query(ctx, "SELECT "+leadColumns+" FROM leads WHERE payload ? 'order' AND payload->>'status' != 'closed' ORDER BY number DESC")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		lead, err := readLead(rows)
		if err != nil {
			return err
		}
		if lead.Order != nil {
			visit(lead)
		}
	}
	return rows.Err()
}

func (s *Store) createAgentChat(ctx context.Context, chat agentChat) error {
	_, err := s.db.Exec(ctx, "INSERT INTO agent_chats (id, version, payload) VALUES ($1, $2, $3)", chat.ID, chat.Version, chat)
	return err
}

func (s *Store) agentChat(ctx context.Context, id string) (agentChat, error) {
	return readJSON[agentChat](s.db.QueryRow(ctx,
		"SELECT payload FROM agent_chats WHERE id=$1 AND updated_at >= now() - interval '24 hours'", id))
}

func (s *Store) updateAgentChat(ctx context.Context, chat *agentChat, lead *Lead, cause *handoffCause) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var version int
	err = tx.QueryRow(ctx, "SELECT version FROM agent_chats WHERE id=$1 AND updated_at >= now() - interval '24 hours' FOR UPDATE", chat.ID).Scan(&version)
	if err != nil {
		return err
	}
	if version != chat.Version {
		return conflict
	}
	if lead != nil {
		err = tx.QueryRow(ctx, "INSERT INTO leads (id,payload) VALUES ($1,$2) RETURNING number", lead.ID, *lead).Scan(&chat.Number)
		if err != nil {
			return err
		}
		if chat.Finished == "handoff" && cause != nil {
			snapshot := handoffSnapshot{Draft: chat.Draft, Cause: *cause, WindowResolved: chat.WindowResolved}
			if err := insertHandoff(ctx, tx, lead.ID, version, snapshot, false); err != nil {
				return err
			}
			rules := chat.Draft.rulesForWork()
			for _, work := range chat.Draft.extraWorks() {
				if _, exists := rules[work.Code]; exists || !editableWorkCode(work.Code) ||
					(cause.Code == work.Code && cause.Category == "missing_rate") {
					continue
				}
				_, decision := evaluateExtra(work, PricingRule{}, false)
				snapshot.Cause = *decision.Cause
				if err := insertHandoff(ctx, tx, lead.ID, version, snapshot, false); err != nil {
					return err
				}
			}
		}
	}
	chat.Version++
	if _, err := tx.Exec(ctx, "UPDATE agent_chats SET version=$2, payload=$3, updated_at=now() WHERE id=$1", chat.ID, chat.Version, chat); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) expireAgentChats(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM agent_chats WHERE updated_at < now() - interval '24 hours'")
	return err
}
