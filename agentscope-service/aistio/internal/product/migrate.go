// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"context"
	"fmt"
	"log"
)

const migrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;
SET search_path TO cp;

CREATE TABLE IF NOT EXISTS users (
    user_id       TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    roles_csv     TEXT NOT NULL DEFAULT 'user',
    created_at    BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS agents (
    row_id            BIGSERIAL PRIMARY KEY,
    owner_id          TEXT NOT NULL,
    agent_id          TEXT NOT NULL,
    workspace_path    TEXT,
    name              TEXT NOT NULL,
    description       TEXT,
    sys_prompt        TEXT,
    model             TEXT,
    max_iters         INT,
    tools_json        TEXT,
    mcp_servers_json  TEXT,
    skills_json       TEXT,
    multiagent_json   TEXT,
    head_version      INT NOT NULL DEFAULT 1,
    archived_at       BIGINT,
    created_at        BIGINT NOT NULL,
    updated_at        BIGINT NOT NULL,
    UNIQUE (owner_id, agent_id)
);

CREATE TABLE IF NOT EXISTS agent_versions (
    row_id         BIGSERIAL PRIMARY KEY,
    owner_id       TEXT NOT NULL,
    agent_id       TEXT NOT NULL,
    version        INT NOT NULL,
    snapshot_json  TEXT NOT NULL,
    created_at     BIGINT NOT NULL,
    UNIQUE (owner_id, agent_id, version)
);

CREATE TABLE IF NOT EXISTS environments (
    row_id         BIGSERIAL PRIMARY KEY,
    environment_id TEXT NOT NULL UNIQUE,
    owner_id       TEXT NOT NULL,
    name           TEXT NOT NULL,
    type           TEXT NOT NULL DEFAULT 'local',
    config_json    TEXT,
    api_key_hash   TEXT,
    archived_at    BIGINT,
    created_at     BIGINT NOT NULL,
    updated_at     BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    row_id                BIGSERIAL PRIMARY KEY,
    session_id            TEXT NOT NULL UNIQUE,
    owner_id              TEXT NOT NULL,
    agent_id              TEXT NOT NULL,
    agent_owner_id        TEXT,
    agent_version         INT,
    agent_ref_type        TEXT,
    agent_overrides_json  TEXT,
    environment_id        TEXT NOT NULL,
    external_key          TEXT,
    memory_store_ids_json TEXT,
    vault_ids_json        TEXT,
    resources_json        TEXT,
    status                TEXT NOT NULL DEFAULT 'idle',
    stop_reason_json      TEXT,
    version               INT NOT NULL DEFAULT 1,
    archived_at           BIGINT,
    created_at            BIGINT NOT NULL,
    updated_at            BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_owner ON sessions (owner_id);
CREATE INDEX IF NOT EXISTS idx_sessions_agent ON sessions (owner_id, agent_id);
CREATE INDEX IF NOT EXISTS idx_sessions_external ON sessions (owner_id, agent_id, environment_id, external_key);

CREATE TABLE IF NOT EXISTS memory_stores (
    row_id      BIGSERIAL PRIMARY KEY,
    store_id    TEXT NOT NULL UNIQUE,
    owner_id    TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT,
    archived_at BIGINT,
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS memories (
    row_id       BIGSERIAL PRIMARY KEY,
    memory_id    TEXT NOT NULL UNIQUE,
    store_id     TEXT NOT NULL,
    path         TEXT NOT NULL,
    content      TEXT NOT NULL DEFAULT '',
    head_version INT NOT NULL DEFAULT 1,
    created_at   BIGINT NOT NULL,
    updated_at   BIGINT NOT NULL,
    UNIQUE (store_id, path)
);

CREATE TABLE IF NOT EXISTS memory_versions (
    row_id     BIGSERIAL PRIMARY KEY,
    memory_id  TEXT NOT NULL,
    version    INT NOT NULL,
    content    TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    UNIQUE (memory_id, version)
);

CREATE TABLE IF NOT EXISTS vaults (
    row_id       BIGSERIAL PRIMARY KEY,
    vault_id     TEXT NOT NULL UNIQUE,
    owner_id     TEXT NOT NULL,
    display_name TEXT NOT NULL,
    metadata_json TEXT,
    archived_at  BIGINT,
    created_at   BIGINT NOT NULL,
    updated_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS vault_credentials (
    row_id      BIGSERIAL PRIMARY KEY,
    credential_id TEXT NOT NULL UNIQUE,
    vault_id    TEXT NOT NULL,
    type        TEXT NOT NULL,
    label       TEXT NOT NULL,
    target      TEXT NOT NULL,
    ciphertext  BYTEA NOT NULL,
    created_at  BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS deployments (
    row_id           BIGSERIAL PRIMARY KEY,
    deployment_id    TEXT NOT NULL UNIQUE,
    owner_id         TEXT NOT NULL,
    name             TEXT NOT NULL,
    agent_id         TEXT NOT NULL,
    agent_version    INT,
    environment_id   TEXT NOT NULL,
    trigger_type     TEXT NOT NULL,
    cron_expression  TEXT,
    webhook_token    TEXT,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    last_run_at      BIGINT,
    last_session_id  TEXT,
    last_status      TEXT,
    last_hands_stats_json TEXT,
    archived_at      BIGINT,
    created_at       BIGINT NOT NULL,
    updated_at       BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_deployments_webhook ON deployments (webhook_token);

CREATE TABLE IF NOT EXISTS resource_shares (
    row_id          BIGSERIAL PRIMARY KEY,
    resource_type   TEXT NOT NULL,
    resource_id     TEXT NOT NULL,
    grantee_user_id TEXT NOT NULL,
    permission      TEXT NOT NULL DEFAULT 'RUN',
    created_at      BIGINT NOT NULL,
    created_by      TEXT,
    UNIQUE (resource_type, resource_id, grantee_user_id)
);

CREATE TABLE IF NOT EXISTS channels (
    channel_id       TEXT PRIMARY KEY,
    owner_id         TEXT NOT NULL,
    type             TEXT NOT NULL,
    dm_scope         TEXT,
    default_agent_id TEXT,
    disabled         BOOLEAN NOT NULL DEFAULT FALSE,
    properties_json  TEXT,
    bindings_json    TEXT,
    runtime_started  BOOLEAN NOT NULL DEFAULT FALSE,
    runtime_error    TEXT,
    runtime_updated_at BIGINT,
    created_at       BIGINT NOT NULL,
    updated_at       BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_channels_owner ON channels (owner_id);

CREATE TABLE IF NOT EXISTS agent_bindings (
    row_id         BIGSERIAL PRIMARY KEY,
    owner_id       TEXT NOT NULL,
    agent_id       TEXT NOT NULL,
    channel_id     TEXT NOT NULL,
    binding_index  INT NOT NULL,
    tier           TEXT NOT NULL,
    payload_json   TEXT,
    created_at     BIGINT NOT NULL,
    UNIQUE (owner_id, agent_id, channel_id, binding_index)
);
CREATE INDEX IF NOT EXISTS idx_agent_bindings_agent ON agent_bindings (owner_id, agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_bindings_channel ON agent_bindings (owner_id, channel_id);

CREATE TABLE IF NOT EXISTS files (
    row_id       BIGSERIAL PRIMARY KEY,
    file_id      TEXT NOT NULL UNIQUE,
    owner_id     TEXT NOT NULL,
    filename     TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'text/plain',
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    content      TEXT NOT NULL DEFAULT '',
    created_at   BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_files_owner ON files (owner_id);
`

const migrationAlterSQL = `
ALTER TABLE channels ADD COLUMN IF NOT EXISTS runtime_started BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE channels ADD COLUMN IF NOT EXISTS runtime_error TEXT;
ALTER TABLE channels ADD COLUMN IF NOT EXISTS runtime_updated_at BIGINT;

ALTER TABLE vault_credentials ADD COLUMN IF NOT EXISTS revision BIGINT NOT NULL DEFAULT 1;

ALTER TABLE agents ADD COLUMN IF NOT EXISTS workspace_id TEXT;

CREATE TABLE IF NOT EXISTS workspaces (
    row_id            BIGSERIAL PRIMARY KEY,
    owner_id          TEXT NOT NULL,
    workspace_id      TEXT NOT NULL,
    name              TEXT NOT NULL,
    description       TEXT,
    tools_json        TEXT,
    mcp_servers_json  TEXT,
    skills_json       TEXT,
    head_version      INT NOT NULL DEFAULT 1,
    archived_at       BIGINT,
    created_at        BIGINT NOT NULL,
    updated_at        BIGINT NOT NULL,
    UNIQUE (owner_id, workspace_id)
);
CREATE INDEX IF NOT EXISTS idx_workspaces_owner ON workspaces (owner_id);

CREATE TABLE IF NOT EXISTS workspace_files (
    row_id       BIGSERIAL PRIMARY KEY,
    owner_id     TEXT NOT NULL,
    scope_type   TEXT NOT NULL,
    scope_id     TEXT NOT NULL,
    path         TEXT NOT NULL,
    content      TEXT NOT NULL DEFAULT '',
    updated_at   BIGINT NOT NULL,
    UNIQUE (owner_id, scope_type, scope_id, path)
);
CREATE INDEX IF NOT EXISTS idx_workspace_files_scope ON workspace_files (owner_id, scope_type, scope_id);

CREATE TABLE IF NOT EXISTS marketplaces (
    row_id          BIGSERIAL PRIMARY KEY,
    owner_id        TEXT NOT NULL,
    marketplace_id  TEXT NOT NULL,
    name            TEXT NOT NULL,
    type            TEXT NOT NULL,
    config_json     TEXT,
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      BIGINT NOT NULL,
    updated_at      BIGINT NOT NULL,
    UNIQUE (owner_id, marketplace_id)
);
CREATE INDEX IF NOT EXISTS idx_marketplaces_owner ON marketplaces (owner_id);

-- Agent session-default mounts (merged when creating sessions if caller omits them).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS default_environment_id TEXT;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS default_vault_ids_json TEXT;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS default_memory_store_ids_json TEXT;

-- Last accepted physical Managed AgentTask scope for monotonic runtime status
-- projection. This lives with the product Session because the runtime Store may
-- use a different PostgreSQL database or the in-memory development driver.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS runtime_agent_task_id TEXT;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS runtime_attempt_id TEXT;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS runtime_dispatch_generation BIGINT;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS runtime_turn_id TEXT;
`

const modelConfigMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.platform_models (
    id                 TEXT PRIMARY KEY,
    display_name       TEXT NOT NULL,
    protocol           TEXT NOT NULL,
    model_id           TEXT NOT NULL,
    base_url           TEXT NOT NULL DEFAULT '',
    api_key_ciphertext TEXT NOT NULL DEFAULT '',
    api_key_mask       TEXT NOT NULL DEFAULT '',
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    is_default         BOOLEAN NOT NULL DEFAULT FALSE,
    max_tokens_limit   INTEGER NOT NULL DEFAULT 8192,
    created_by         TEXT NOT NULL DEFAULT '',
    updated_by         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cp.user_custom_models (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL,
    display_name       TEXT NOT NULL,
    protocol           TEXT NOT NULL,
    model_id           TEXT NOT NULL,
    base_url           TEXT NOT NULL DEFAULT '',
    api_key_ciphertext TEXT NOT NULL DEFAULT '',
    api_key_mask       TEXT NOT NULL DEFAULT '',
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_user_custom_models_user_id ON cp.user_custom_models (user_id);

CREATE TABLE IF NOT EXISTS cp.bot_model_configs (
    agent_id     TEXT PRIMARY KEY,
    model_source TEXT NOT NULL DEFAULT '',
    model_ref_id TEXT NOT NULL DEFAULT '',
    params_json  TEXT NOT NULL DEFAULT '{}',
    locked       BOOLEAN NOT NULL DEFAULT FALSE,
    updated_by   TEXT NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cp.conversation_model_prefs (
    user_id      TEXT NOT NULL,
    session_id   TEXT NOT NULL,
    agent_id     TEXT NOT NULL DEFAULT '',
    model_source TEXT NOT NULL DEFAULT '',
    model_ref_id TEXT NOT NULL DEFAULT '',
    params_json  TEXT NOT NULL DEFAULT '{}',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, session_id)
);
`


const quotaAuditMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.token_quota_rules (
    id           TEXT PRIMARY KEY,
    scope_type   TEXT NOT NULL CHECK (scope_type IN ('global','department','user','agent')),
    scope_id     TEXT NOT NULL DEFAULT '',
    period       TEXT NOT NULL CHECK (period IN ('daily','monthly')),
    limit_tokens BIGINT NOT NULL CHECK (limit_tokens > 0),
    warn_percent INT NOT NULL DEFAULT 80 CHECK (warn_percent BETWEEN 1 AND 100),
    action       TEXT NOT NULL DEFAULT 'warn' CHECK (action IN ('warn','block')),
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    note         TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    updated_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_token_quota_rules_scope
    ON cp.token_quota_rules (scope_type, scope_id, period);

CREATE TABLE IF NOT EXISTS cp.admin_audit_logs (
    id                TEXT PRIMARY KEY,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    actor_user_id     TEXT NOT NULL DEFAULT '',
    actor_employee_no TEXT NOT NULL DEFAULT '',
    actor_name        TEXT NOT NULL DEFAULT '',
    actor_roles       TEXT NOT NULL DEFAULT '',
    action            TEXT NOT NULL,
    target_type       TEXT NOT NULL DEFAULT '',
    target_id         TEXT NOT NULL DEFAULT '',
    summary_json      JSONB NOT NULL DEFAULT '{}'::jsonb,
    status            TEXT NOT NULL DEFAULT 'success' CHECK (status IN ('success','denied','blocked','failed')),
    source            TEXT NOT NULL DEFAULT '',
    ip_or_channel     TEXT NOT NULL DEFAULT '',
    dedup_key         TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_admin_audit_logs_dedup
    ON cp.admin_audit_logs (dedup_key)
    WHERE dedup_key IS NOT NULL AND dedup_key <> '';
CREATE INDEX IF NOT EXISTS idx_admin_audit_logs_time
    ON cp.admin_audit_logs (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_admin_audit_logs_actor
    ON cp.admin_audit_logs (actor_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_admin_audit_logs_action
    ON cp.admin_audit_logs (action, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_admin_audit_logs_target
    ON cp.admin_audit_logs (target_type, target_id, created_at DESC);
`

func migrate(ctx context.Context, db *DB) error {
	log.Printf("running cp schema migration")
	if _, err := db.Pool.Exec(ctx, migrationSQL+channelWorkMigrationSQL+oauthMigrationSQL+workspacePublicationMigration); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, migrationAlterSQL); err != nil {
		return fmt.Errorf("migrate alter: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, accountManagementSQL); err != nil {
		return fmt.Errorf("migrate accounts: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, connectorMarketplaceMigrationSQL); err != nil {
		return fmt.Errorf("migrate connectors: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, globalConnectorsMigrationSQL); err != nil {
		return fmt.Errorf("migrate global connectors: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, connectorSubmissionsMigrationSQL); err != nil {
		return fmt.Errorf("migrate connector submissions: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, plazaMigrationSQL); err != nil {
		return fmt.Errorf("migrate plaza: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, enterpriseAuthMigrationSQL); err != nil {
		return fmt.Errorf("migrate enterprise auth: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, modelConfigMigrationSQL); err != nil {
		return fmt.Errorf("migrate model config: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, quotaAuditMigrationSQL); err != nil {
		return fmt.Errorf("migrate quota audit: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, templatesKBMigrationSQL); err != nil {
		return fmt.Errorf("migrate templates kb: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, dingtalkBriefingMigrationSQL); err != nil {
		return fmt.Errorf("migrate dingtalk briefing: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, dwsAvatarMigrationSQL); err != nil {
		return fmt.Errorf("migrate dws avatar: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, userMemoryMigrationSQL); err != nil {
		return fmt.Errorf("migrate user memory: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, credentialEncryptionMigrationSQL); err != nil {
		return fmt.Errorf("migrate credential encryption: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, toolApprovalMigrationSQL); err != nil {
		return fmt.Errorf("migrate tool approval: %w", err)
	}
	if _, err := db.Pool.Exec(ctx, credentialFormsMigrationSQL); err != nil {
		return fmt.Errorf("migrate credential forms: %w", err)
	}
	if err := seedBuiltinConnectorTemplates(ctx, db); err != nil {
		return fmt.Errorf("seed connector templates: %w", err)
	}
	log.Printf("cp schema migration complete")
	return nil
}
