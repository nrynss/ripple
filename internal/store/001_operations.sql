CREATE TABLE monitor_state (
    source_url TEXT PRIMARY KEY NOT NULL,
    etag TEXT,
    last_modified TEXT,
    checked_at TEXT,
    document_sha256 TEXT
);

CREATE TABLE runs (
    id TEXT PRIMARY KEY NOT NULL,
    base_commit TEXT NOT NULL,
    candidate_commit TEXT NOT NULL,
    evaluator_sha256 TEXT NOT NULL,
    dataset_sha256 TEXT NOT NULL,
    evaluation_date TEXT NOT NULL,
    status TEXT NOT NULL,
    sandbox_id TEXT,
    cleanup_status TEXT,
    output_sha256 TEXT,
    started_at TEXT NOT NULL,
    finished_at TEXT
);

CREATE TABLE decisions (
    id TEXT PRIMARY KEY NOT NULL,
    case_id TEXT NOT NULL,
    previous_id TEXT REFERENCES decisions(id),
    run_id TEXT REFERENCES runs(id),
    policy_commit TEXT NOT NULL,
    verdict TEXT NOT NULL CHECK (verdict IN ('eligible', 'ineligible', 'unknown')),
    trace_json TEXT NOT NULL,
    decided_at TEXT NOT NULL,
    UNIQUE (case_id, run_id)
);

CREATE TABLE approvals (
    id TEXT PRIMARY KEY NOT NULL,
    run_id TEXT NOT NULL REFERENCES runs(id),
    reviewer TEXT NOT NULL,
    approved_at TEXT NOT NULL,
    effective_date TEXT NOT NULL,
    status TEXT NOT NULL,
    merged_commit TEXT
);
