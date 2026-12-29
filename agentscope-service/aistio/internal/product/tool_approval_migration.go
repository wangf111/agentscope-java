// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

const toolApprovalMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.user_tool_approval_settings (
    user_id    TEXT PRIMARY KEY,
    mode       TEXT NOT NULL DEFAULT 'auto_review' CHECK (mode IN ('auto_review', 'run_all')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cp.tool_approval_rules (
    rule_id                TEXT PRIMARY KEY,
    scope                  TEXT NOT NULL CHECK (scope IN ('enterprise', 'personal')),
    owner_user_id          TEXT NOT NULL DEFAULT '',
    effect                 TEXT NOT NULL CHECK (effect IN ('ask', 'never')),
    raw_text               TEXT NOT NULL,
    parsed_tools_json      TEXT NOT NULL DEFAULT '[]',
    parsed_conditions_json TEXT NOT NULL DEFAULT '{}',
    parse_status           TEXT NOT NULL DEFAULT 'active' CHECK (parse_status IN ('active', 'invalid')),
    parse_error            TEXT NOT NULL DEFAULT '',
    created_by             TEXT NOT NULL DEFAULT '',
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tool_approval_rules_scope_owner
    ON cp.tool_approval_rules (scope, owner_user_id, created_at DESC);
`
