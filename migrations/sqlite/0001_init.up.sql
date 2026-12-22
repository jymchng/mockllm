-- MockLLM initial schema. Kept dialect-neutral (TEXT/INTEGER/BIGINT only) so
-- the same file applies to SQLite and PostgreSQL.
CREATE TABLE IF NOT EXISTS recordings (
	id TEXT PRIMARY KEY,
	tenant_id TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	providers TEXT NOT NULL DEFAULT '[]',
	configuration TEXT NOT NULL DEFAULT '{}',
	error TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL DEFAULT '',
	stopped_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS recorded_interactions (
	id TEXT PRIMARY KEY,
	recording_id TEXT NOT NULL,
	sequence INTEGER NOT NULL DEFAULT 0,
	provider TEXT NOT NULL,
	method TEXT NOT NULL,
	path TEXT NOT NULL,
	query TEXT NOT NULL DEFAULT '',
	request_headers TEXT NOT NULL DEFAULT '{}',
	request_body_ref TEXT NOT NULL DEFAULT '',
	request_hash TEXT NOT NULL DEFAULT '',
	response_status INTEGER NOT NULL DEFAULT 0,
	response_headers TEXT NOT NULL DEFAULT '{}',
	response_body_ref TEXT NOT NULL DEFAULT '',
	response_hash TEXT NOT NULL DEFAULT '',
	is_streaming INTEGER NOT NULL DEFAULT 0,
	started_at TEXT NOT NULL DEFAULT '',
	completed_at TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	capture_status TEXT NOT NULL DEFAULT 'ok',
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_recorded_interactions_recording
	ON recorded_interactions(recording_id, sequence);

CREATE TABLE IF NOT EXISTS stream_events (
	id TEXT PRIMARY KEY,
	interaction_id TEXT NOT NULL,
	sequence INTEGER NOT NULL DEFAULT 0,
	event_type TEXT NOT NULL DEFAULT '',
	raw_data_ref TEXT NOT NULL DEFAULT '',
	parsed_data TEXT NOT NULL DEFAULT '',
	timestamp_offset_ms INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_stream_events_interaction
	ON stream_events(interaction_id, sequence);

CREATE TABLE IF NOT EXISTS transcripts (
	id TEXT PRIMARY KEY,
	tenant_id TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	version INTEGER NOT NULL DEFAULT 1,
	source_recording_id TEXT NOT NULL DEFAULT '',
	content_hash TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'ready',
	replayable INTEGER NOT NULL DEFAULT 0,
	interaction_count INTEGER NOT NULL DEFAULT 0,
	providers TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS transcript_interactions (
	id TEXT PRIMARY KEY,
	transcript_id TEXT NOT NULL,
	sequence INTEGER NOT NULL DEFAULT 0,
	recorded_interaction_id TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL,
	method TEXT NOT NULL,
	path TEXT NOT NULL,
	query TEXT NOT NULL DEFAULT '',
	request_json TEXT NOT NULL DEFAULT '{}',
	request_hash TEXT NOT NULL DEFAULT '',
	response_status INTEGER NOT NULL DEFAULT 0,
	is_streaming INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_transcript_interactions
	ON transcript_interactions(transcript_id, sequence);

CREATE TABLE IF NOT EXISTS replay_sessions (
	id TEXT PRIMARY KEY,
	tenant_id TEXT NOT NULL DEFAULT 'default',
	transcript_id TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	cursor INTEGER NOT NULL DEFAULT 0,
	auto INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT '',
	closed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_replay_sessions_transcript
	ON replay_sessions(transcript_id);

CREATE TABLE IF NOT EXISTS replay_executions (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	interaction_id TEXT NOT NULL DEFAULT '',
	request_hash TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL DEFAULT '',
	completed_at TEXT NOT NULL DEFAULT '',
	mismatch_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_replay_executions_session
	ON replay_executions(session_id);
