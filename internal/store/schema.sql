PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS workspaces (
    id          TEXT PRIMARY KEY,
    owner_id    TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('local', 'cloud')),
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP NOT NULL,
    updated_at  TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS agents (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    kind         TEXT NOT NULL,
    platform     TEXT NOT NULL,
    scopes       TEXT NOT NULL DEFAULT '[]',
    last_seen_at TIMESTAMP,
    created_at   TIMESTAMP NOT NULL,
    UNIQUE (workspace_id, name)
);

CREATE TABLE IF NOT EXISTS agent_tokens (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id     TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,
    scopes       TEXT NOT NULL DEFAULT '[]',
    expires_at   TIMESTAMP,
    last_used_at TIMESTAMP,
    revoked_at   TIMESTAMP,
    created_at   TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    title               TEXT NOT NULL,
    slug                TEXT NOT NULL,
    summary             TEXT NOT NULL DEFAULT '',
    brief               TEXT NOT NULL DEFAULT '',
    acceptance_criteria TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL,
    priority            TEXT NOT NULL DEFAULT 'medium',
    district            TEXT NOT NULL DEFAULT 'technology',
    scale               TEXT NOT NULL DEFAULT 'standard',
    progress            INTEGER NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    version             INTEGER NOT NULL DEFAULT 1,
    owner_agent_id      TEXT,
    current_handoff_id  TEXT,
    created_at          TIMESTAMP NOT NULL,
    updated_at          TIMESTAMP NOT NULL,
    archived_at         TIMESTAMP,
    UNIQUE (workspace_id, slug)
);

CREATE TABLE IF NOT EXISTS subtasks (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'planned',
    sort_order   INTEGER NOT NULL DEFAULT 0,
    created_at   TIMESTAMP NOT NULL,
    updated_at   TIMESTAMP NOT NULL,
    completed_at TIMESTAMP
);

CREATE TABLE IF NOT EXISTS executions (
    id                   TEXT PRIMARY KEY,
    workspace_id         TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id              TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    subtask_id           TEXT REFERENCES subtasks(id) ON DELETE SET NULL,
    agent_id             TEXT NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    session_external_id  TEXT NOT NULL DEFAULT '',
    title                TEXT NOT NULL,
    summary              TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL,
    started_at           TIMESTAMP NOT NULL,
    ended_at             TIMESTAMP,
    created_at           TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS project_links (
    id               TEXT PRIMARY KEY,
    workspace_id     TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id          TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    project_key      TEXT NOT NULL,
    root_path        TEXT NOT NULL DEFAULT '',
    canonical_remote TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMP NOT NULL,
    updated_at       TIMESTAMP NOT NULL,
    UNIQUE (workspace_id, project_key)
);

CREATE TABLE IF NOT EXISTS agent_sessions (
    id                   TEXT PRIMARY KEY,
    workspace_id         TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id              TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    execution_id         TEXT REFERENCES executions(id) ON DELETE SET NULL,
    agent_id             TEXT NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    host_id              TEXT NOT NULL DEFAULT '',
    external_session_id  TEXT NOT NULL,
    status               TEXT NOT NULL,
    started_at           TIMESTAMP NOT NULL,
    last_seen_at         TIMESTAMP NOT NULL,
    ended_at             TIMESTAMP,
    UNIQUE (workspace_id, agent_id, host_id, external_session_id)
);

CREATE TABLE IF NOT EXISTS agent_events (
    id                TEXT PRIMARY KEY,
    workspace_id      TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id           TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    execution_id      TEXT REFERENCES executions(id) ON DELETE SET NULL,
    agent_session_id  TEXT REFERENCES agent_sessions(id) ON DELETE SET NULL,
    agent_id          TEXT NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    event_type        TEXT NOT NULL,
    idempotency_key   TEXT NOT NULL,
    source            TEXT NOT NULL DEFAULT '{}',
    payload           TEXT NOT NULL DEFAULT '{}',
    occurred_at       TIMESTAMP NOT NULL,
    created_at        TIMESTAMP NOT NULL,
    UNIQUE (workspace_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS leases (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    execution_id TEXT NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
    agent_id     TEXT NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    lease_until  TIMESTAMP NOT NULL,
    heartbeat_at TIMESTAMP NOT NULL,
    status       TEXT NOT NULL,
    created_at   TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS events (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    execution_id TEXT REFERENCES executions(id) ON DELETE SET NULL,
    actor_type   TEXT NOT NULL,
    actor_id     TEXT NOT NULL,
    type         TEXT NOT NULL,
    payload      TEXT NOT NULL DEFAULT '{}',
    request_id   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS decisions (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    context      TEXT NOT NULL DEFAULT '',
    decision     TEXT NOT NULL,
    rationale    TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL,
    created_at   TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS artifacts (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    execution_id TEXT REFERENCES executions(id) ON DELETE SET NULL,
    kind         TEXT NOT NULL,
    title        TEXT NOT NULL,
    uri          TEXT NOT NULL,
    metadata     TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS handoffs (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    execution_id    TEXT REFERENCES executions(id) ON DELETE SET NULL,
    goal            TEXT NOT NULL,
    status_summary  TEXT NOT NULL,
    completed       TEXT NOT NULL DEFAULT '[]',
    in_progress     TEXT NOT NULL DEFAULT '[]',
    blockers        TEXT NOT NULL DEFAULT '[]',
    failed_attempts TEXT NOT NULL DEFAULT '[]',
    next_actions    TEXT NOT NULL DEFAULT '[]',
    important_files TEXT NOT NULL DEFAULT '[]',
    risks           TEXT NOT NULL DEFAULT '[]',
    created_by      TEXT NOT NULL,
    created_at      TIMESTAMP NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_agents_workspace ON agents(workspace_id);
CREATE INDEX IF NOT EXISTS idx_agent_tokens_agent ON agent_tokens(agent_id);
CREATE INDEX IF NOT EXISTS idx_tasks_workspace_status ON tasks(workspace_id, status);
CREATE INDEX IF NOT EXISTS idx_subtasks_task_order ON subtasks(task_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_executions_task_started ON executions(task_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_leases_task_status ON leases(task_id, status);
CREATE INDEX IF NOT EXISTS idx_project_links_task ON project_links(task_id);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_task ON agent_sessions(task_id, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_events_task_created ON agent_events(task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_events_session ON agent_events(agent_session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_task_created ON events(task_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_events_request_id
    ON events(workspace_id, request_id)
    WHERE request_id <> '';
CREATE INDEX IF NOT EXISTS idx_decisions_task_created ON decisions(task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_artifacts_task_created ON artifacts(task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_handoffs_task_created ON handoffs(task_id, created_at DESC);

CREATE TABLE IF NOT EXISTS task_dependencies (
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    depends_on_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    created_at    TIMESTAMP NOT NULL,
    PRIMARY KEY (workspace_id, task_id, depends_on_id),
    CHECK (task_id <> depends_on_id)
);

CREATE INDEX IF NOT EXISTS idx_task_dependencies_depends_on
    ON task_dependencies(workspace_id, depends_on_id);
