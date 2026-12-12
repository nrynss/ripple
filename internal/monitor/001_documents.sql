CREATE TABLE monitored_documents (
 mode TEXT NOT NULL,
 document_id TEXT NOT NULL,
 canonical_url TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 text_sha256 TEXT NOT NULL,
 passage TEXT NOT NULL,
 published_at TEXT NOT NULL,
 discovered_at TEXT NOT NULL,
 status TEXT NOT NULL,
 PRIMARY KEY(mode, document_id, sha256)
);
CREATE INDEX monitor_text ON monitored_documents(mode,document_id,text_sha256);
