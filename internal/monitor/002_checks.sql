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
