package product

import (
	"context"
	"os"
	"testing"
)

func TestMigration0113SkipsMissingAgentColumnsAndAppliesWhenPresent(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Fatal("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	up, err := os.ReadFile("../store/postgres/migrations/0113_backfill_staff_private_bots.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../store/postgres/migrations/0113_backfill_staff_private_bots.down.sql")
	if err != nil {
		t.Fatal(err)
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	if _, err = tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS rt"); err != nil {
		t.Fatal(err)
	}
	var existed bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('rt.agents') IS NOT NULL").Scan(&existed); err != nil {
		t.Fatal(err)
	}
	if existed {
		if _, err = tx.Exec(ctx, "ALTER TABLE rt.agents RENAME TO agents_saved_0113"); err != nil {
			t.Fatal(err)
		}
	}

	if _, err = tx.Exec(ctx, "CREATE TABLE rt.agents (id UUID PRIMARY KEY, tenant TEXT NOT NULL, namespace TEXT NOT NULL, agent_key TEXT NOT NULL, display_name TEXT NOT NULL, description TEXT, status TEXT NOT NULL, archived_at TIMESTAMPTZ)"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, string(up)); err != nil {
		t.Fatalf("0113 up without columns: %v", err)
	}
	if _, err = tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("0113 down without columns: %v", err)
	}
	if _, err = tx.Exec(ctx, "DROP TABLE rt.agents"); err != nil {
		t.Fatal(err)
	}

	if _, err = tx.Exec(ctx, "CREATE TABLE rt.agents (id UUID PRIMARY KEY, tenant TEXT NOT NULL, namespace TEXT NOT NULL, agent_key TEXT NOT NULL, display_name TEXT NOT NULL, description TEXT, owner_type TEXT, owner_ref TEXT, status TEXT NOT NULL, capabilities JSONB, labels JSONB, metadata JSONB, version BIGINT NOT NULL DEFAULT 1, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), archived_at TIMESTAMPTZ)"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, string(up)); err != nil {
		t.Fatalf("0113 up with columns: %v", err)
	}
	if _, err = tx.Exec(ctx, string(up)); err != nil {
		t.Fatalf("0113 up idempotent: %v", err)
	}
	if _, err = tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("0113 down with columns: %v", err)
	}
}
