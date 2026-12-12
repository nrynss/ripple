-- The last check per mode. It also carries the rate limit across restarts.
CREATE TABLE monitor_checks (
 mode TEXT PRIMARY KEY NOT NULL,
 started_at TEXT NOT NULL,
 finished_at TEXT NOT NULL,
 succeeded_at TEXT NOT NULL,
 outcome TEXT NOT NULL,
 listed INTEGER NOT NULL,
 found INTEGER NOT NULL,
 failed INTEGER NOT NULL,
 remaining INTEGER NOT NULL
);
-- The listing covers one day, so unread releases must outlive it.
CREATE TABLE monitor_pending (
 mode TEXT NOT NULL,
 document_id TEXT NOT NULL,
 listed_at TEXT NOT NULL,
 PRIMARY KEY(mode, document_id)
);
