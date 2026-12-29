// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

const credentialFormsMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.credential_form_requests (
    form_id        TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL,
    session_id     TEXT NOT NULL,
    agent_id       TEXT NOT NULL DEFAULT '',
    tool_call_id   TEXT NOT NULL DEFAULT '',
    purpose        TEXT NOT NULL DEFAULT 'initial_setup',
    operation      TEXT NOT NULL CHECK (operation IN ('create', 'replace')),
    target_type    TEXT NOT NULL,
    target_id      TEXT NOT NULL DEFAULT '',
    target_name    TEXT NOT NULL DEFAULT '',
    draft_id       TEXT NOT NULL DEFAULT '',
    target_version TEXT NOT NULL DEFAULT '',
    scope          TEXT NOT NULL DEFAULT 'personal',
    fields_json    TEXT NOT NULL DEFAULT '[]',
    draft_json     TEXT NOT NULL DEFAULT '{}',
    token_hash     TEXT NOT NULL DEFAULT '',
    retry_count    INT NOT NULL DEFAULT 0,
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'saved', 'cancelled', 'expired', 'failed')),
    expires_at     TIMESTAMPTZ NOT NULL,
    credential_ref TEXT NOT NULL DEFAULT '',
    resumed_at     TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_credential_forms_user_session
    ON cp.credential_form_requests (user_id, session_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_credential_forms_expires
    ON cp.credential_form_requests (status, expires_at);
`
