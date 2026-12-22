// Package sqlstore implements storage.Store on top of SQLite (modernc,
// pure Go, default development driver) and PostgreSQL (pgx via database/sql).
// The schema is dialect-neutral; the only dialect difference is placeholder
// rebinding (? -> $n for PostgreSQL).
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/mockllm/mockllm/internal/storage"

	_ "modernc.org/sqlite"
)

// Dialect names.
const (
	DialectSQLite   = "sqlite"
	DialectPostgres = "postgres"
)

// pgDriverName is the database/sql driver name registered for pgx.
const pgDriverName = "mockllm_postgres"

var pgRegisterOnce sync.Once

func registerPGDriver() {
	pgRegisterOnce.Do(func() {
		sql.Register(pgDriverName, stdlib.GetDefaultDriver())
	})
}

// Store implements storage.Store.
type Store struct {
	db      *sql.DB
	dialect string
	log     *slog.Logger
}

// Open connects, verifies connectivity, and applies pending migrations.
func Open(dialect, dsn string, maxOpen, maxIdle int, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	var (
		db  *sql.DB
		err error
	)
	switch dialect {
	case DialectSQLite:
		db, err = sql.Open("sqlite", dsn)
	case DialectPostgres:
		registerPGDriver()
		db, err = sql.Open(pgDriverName, dsn)
	default:
		return nil, fmt.Errorf("unknown sql dialect %q", dialect)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", dialect, err)
	}
	// SQLite in WAL mode serializes writes; a single connection avoids
	// SQLITE_BUSY contention under concurrent replay while keeping results
	// identical to the PostgreSQL driver.
	if dialect == DialectSQLite {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		if maxOpen > 0 {
			db.SetMaxOpenConns(maxOpen)
		}
		if maxIdle > 0 {
			db.SetMaxIdleConns(maxIdle)
		}
	}
	s := &Store{db: db, dialect: dialect, log: log}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping %s database: %w", dialect, err)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	return s, nil
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Close releases database connections.
func (s *Store) Close() error { return s.db.Close() }

// bind adapts ? placeholders for PostgreSQL ($1..$n).
func (s *Store) bind(query string) string {
	if s.dialect != DialectPostgres {
		return query
	}
	var sb strings.Builder
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			sb.WriteByte('$')
			sb.WriteString(strconv.Itoa(n))
			continue
		}
		sb.WriteByte(query[i])
	}
	return sb.String()
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ErrNotFound
	}
	return err
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

type scanner interface{ Scan(dest ...any) error }

const recordingCols = `id, tenant_id, name, status, providers, configuration, error,
        started_at, stopped_at, created_at, updated_at`

func scanRecording(row scanner) (*storage.Recording, error) {
	var (
		rec                            storage.Recording
		providers, configuration, null string
	)
	if err := row.Scan(&rec.ID, &rec.TenantID, &rec.Name, &rec.Status, &providers,
		&configuration, &rec.Error, &rec.StartedAt, &rec.StoppedAt, &rec.CreatedAt, &null); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal([]byte(providers), &rec.Providers)
	_ = json.Unmarshal([]byte(configuration), &rec.Configuration)
	return &rec, nil
}

const interactionCols = `id, recording_id, sequence, provider, method, path, query,
        request_headers, request_body_ref, request_hash,
        response_status, response_headers, response_body_ref, response_hash,
        is_streaming, started_at, completed_at, duration_ms, error, capture_status, created_at`

func scanInteraction(row scanner) (*storage.RecordedInteraction, error) {
	var (
		in                            storage.RecordedInteraction
		reqHeaders, respHeaders, null string
		isStreaming, duration         int64
		respStatus                    int64
	)
	if err := row.Scan(&in.ID, &in.RecordingID, &in.Sequence, &in.Provider, &in.Method,
		&in.Path, &in.Query, &reqHeaders, &in.RequestBodyRef, &in.RequestHash,
		&respStatus, &respHeaders, &in.ResponseBodyRef, &in.ResponseHash,
		&isStreaming, &in.StartedAt, &in.CompletedAt, &duration, &in.Error, &in.CaptureStatus, &null); err != nil {
		return nil, notFound(err)
	}
	in.RequestHeaders = []byte(reqHeaders)
	in.ResponseHeaders = []byte(respHeaders)
	in.ResponseStatus = int(respStatus)
	in.IsStreaming = isStreaming != 0
	in.DurationMs = duration
	return &in, nil
}

const streamEventCols = `id, interaction_id, sequence, event_type, raw_data_ref, parsed_data, timestamp_offset_ms, created_at`

func scanStreamEvent(row scanner) (*storage.StreamEvent, error) {
	var (
		ev        storage.StreamEvent
		raw, data string
		offset    int64
	)
	if err := row.Scan(&ev.ID, &ev.InteractionID, &ev.Sequence, &ev.EventType,
		&raw, &data, &offset, &ev.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	ev.RawDataRef = raw
	ev.ParsedData = data
	ev.TimestampOffsetMs = offset
	return &ev, nil
}

const transcriptCols = `id, tenant_id, name, version, source_recording_id, content_hash,
        status, replayable, interaction_count, providers, created_at`

func scanTranscript(row scanner) (*storage.Transcript, error) {
	var (
		t               storage.Transcript
		providers, null string
		replayable      int64
		version, count  int64
	)
	if err := row.Scan(&t.ID, &t.TenantID, &t.Name, &version, &t.SourceRecordingID,
		&t.ContentHash, &t.Status, &replayable, &count, &providers, &null); err != nil {
		return nil, notFound(err)
	}
	t.Version = version
	t.Replayable = replayable != 0
	t.InteractionCount = count
	_ = json.Unmarshal([]byte(providers), &t.Providers)
	return &t, nil
}

const transcriptInteractionCols = `id, transcript_id, sequence, recorded_interaction_id,
        provider, method, path, query, request_json, request_hash, response_status, is_streaming, created_at`

func scanTranscriptInteraction(row scanner) (*storage.TranscriptInteraction, error) {
	var (
		ti                   storage.TranscriptInteraction
		requestJSON, null    string
		respStatus, streamed int64
	)
	if err := row.Scan(&ti.ID, &ti.TranscriptID, &ti.Sequence, &ti.RecordedInteractionID,
		&ti.Provider, &ti.Method, &ti.Path, &ti.Query, &requestJSON, &ti.RequestHash,
		&respStatus, &streamed, &null); err != nil {
		return nil, notFound(err)
	}
	ti.RequestJSON = requestJSON
	ti.ResponseStatus = int(respStatus)
	ti.IsStreaming = streamed != 0
	return &ti, nil
}

const sessionCols = `id, tenant_id, transcript_id, name, status, cursor, auto, created_at, updated_at, closed_at`

func scanSession(row scanner) (*storage.ReplaySession, error) {
	var (
		sess         storage.ReplaySession
		cursor, auto int64
		null         string
	)
	if err := row.Scan(&sess.ID, &sess.TenantID, &sess.TranscriptID, &sess.Name, &sess.Status,
		&cursor, &auto, &sess.CreatedAt, &sess.UpdatedAt, &null); err != nil {
		return nil, notFound(err)
	}
	sess.Cursor = cursor
	sess.Auto = auto != 0
	sess.ClosedAt = ""
	return &sess, nil
}

const executionCols = `id, session_id, interaction_id, request_hash, status, started_at, completed_at, mismatch_reason`

func scanExecution(row scanner) (*storage.ReplayExecution, error) {
	var e storage.ReplayExecution
	if err := row.Scan(&e.ID, &e.SessionID, &e.InteractionID, &e.RequestHash, &e.Status,
		&e.StartedAt, &e.CompletedAt, &e.MismatchReason); err != nil {
		return nil, notFound(err)
	}
	return &e, nil
}

func (s *Store) CreateRecording(ctx context.Context, rec *storage.Recording) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO recordings (`+recordingCols+`)
                VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
		rec.ID, rec.TenantID, rec.Name, rec.Status, toJSON(rec.Providers), toJSON(rec.Configuration),
		rec.Error, rec.StartedAt, rec.StoppedAt, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert recording: %w", err)
	}
	return nil
}

func (s *Store) GetRecording(ctx context.Context, id string) (*storage.Recording, error) {
	return scanRecording(s.db.QueryRowContext(ctx,
		s.bind(`SELECT `+recordingCols+` FROM recordings WHERE id = ?`), id))
}

func (s *Store) ListRecordings(ctx context.Context, f storage.RecordingFilter) ([]*storage.Recording, error) {
	q := `SELECT ` + recordingCols + ` FROM recordings`
	args := []any{}
	if f.Status != "" {
		q += ` WHERE status = ?`
		args = append(args, f.Status)
	}
	q += ` ORDER BY created_at DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.Recording
	for rows.Next() {
		rec, err := scanRecording(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) UpdateRecording(ctx context.Context, rec *storage.Recording) error {
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE recordings SET tenant_id=?, name=?, status=?,
                providers=?, configuration=?, error=?, started_at=?, stopped_at=?, created_at=?, updated_at=?
                WHERE id=?`),
		rec.TenantID, rec.Name, rec.Status, toJSON(rec.Providers), toJSON(rec.Configuration),
		rec.Error, rec.StartedAt, rec.StoppedAt, rec.CreatedAt, rec.UpdatedAt, rec.ID)
	if err != nil {
		return fmt.Errorf("update recording: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return storage.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteRecording(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM stream_events WHERE interaction_id IN
                (SELECT id FROM recorded_interactions WHERE recording_id = ?)`), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM recorded_interactions WHERE recording_id = ?`), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM recordings WHERE id = ?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MarkActiveRecordingsIncomplete(ctx context.Context, reason string) error {
	_, err := s.db.ExecContext(ctx, s.bind(`UPDATE recordings SET status='incomplete', error = ?,
                updated_at = ? WHERE status IN ('active','paused','stopping')`),
		reason, storage.NowUTC())
	return err
}

func (s *Store) CreateInteraction(ctx context.Context, in *storage.RecordedInteraction) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO recorded_interactions (`+interactionCols+`)
                VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		in.ID, in.RecordingID, in.Sequence, in.Provider, in.Method, in.Path, in.Query,
		string(in.RequestHeaders), in.RequestBodyRef, in.RequestHash,
		in.ResponseStatus, string(in.ResponseHeaders), in.ResponseBodyRef, in.ResponseHash,
		b2i(in.IsStreaming), in.StartedAt, in.CompletedAt, in.DurationMs, in.Error, in.CaptureStatus, in.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert interaction: %w", err)
	}
	return nil
}

func (s *Store) GetInteraction(ctx context.Context, recordingID, id string) (*storage.RecordedInteraction, error) {
	return scanInteraction(s.db.QueryRowContext(ctx,
		s.bind(`SELECT `+interactionCols+` FROM recorded_interactions WHERE id = ? AND recording_id = ?`),
		id, recordingID))
}

func (s *Store) ListInteractions(ctx context.Context, recordingID string) ([]*storage.RecordedInteraction, error) {
	rows, err := s.db.QueryContext(ctx,
		s.bind(`SELECT `+interactionCols+` FROM recorded_interactions WHERE recording_id = ? ORDER BY sequence ASC`),
		recordingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.RecordedInteraction
	for rows.Next() {
		in, err := scanInteraction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) CreateStreamEvents(ctx context.Context, interactionID string, events []*storage.StreamEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, ev := range events {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO stream_events (`+streamEventCols+`)
                        VALUES (?,?,?,?,?,?,?,?)`),
			ev.ID, interactionID, ev.Sequence, ev.EventType, ev.RawDataRef, ev.ParsedData,
			ev.TimestampOffsetMs, ev.CreatedAt); err != nil {
			return fmt.Errorf("insert stream event: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) ListStreamEvents(ctx context.Context, interactionID string) ([]*storage.StreamEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		s.bind(`SELECT `+streamEventCols+` FROM stream_events WHERE interaction_id = ? ORDER BY sequence ASC`),
		interactionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.StreamEvent
	for rows.Next() {
		ev, err := scanStreamEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) CreateTranscript(ctx context.Context, t *storage.Transcript, ints []*storage.TranscriptInteraction) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO transcripts (`+transcriptCols+`)
                VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
		t.ID, t.TenantID, t.Name, t.Version, t.SourceRecordingID, t.ContentHash, t.Status,
		b2i(t.Replayable), t.InteractionCount, toJSON(t.Providers), t.CreatedAt); err != nil {
		return fmt.Errorf("insert transcript: %w", err)
	}
	for _, ti := range ints {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO transcript_interactions (`+transcriptInteractionCols+`)
                        VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`),
			ti.ID, ti.TranscriptID, ti.Sequence, ti.RecordedInteractionID, ti.Provider, ti.Method,
			ti.Path, ti.Query, ti.RequestJSON, ti.RequestHash, ti.ResponseStatus, b2i(ti.IsStreaming), ti.CreatedAt); err != nil {
			return fmt.Errorf("insert transcript interaction: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) GetTranscript(ctx context.Context, id string) (*storage.Transcript, error) {
	return scanTranscript(s.db.QueryRowContext(ctx,
		s.bind(`SELECT `+transcriptCols+` FROM transcripts WHERE id = ?`), id))
}

func (s *Store) GetTranscriptBySourceHash(ctx context.Context, sourceRecordingID, contentHash string) (*storage.Transcript, error) {
	return scanTranscript(s.db.QueryRowContext(ctx,
		s.bind(`SELECT `+transcriptCols+` FROM transcripts WHERE source_recording_id = ? AND content_hash = ?`),
		sourceRecordingID, contentHash))
}

func (s *Store) ListTranscripts(ctx context.Context) ([]*storage.Transcript, error) {
	rows, err := s.db.QueryContext(ctx,
		s.bind(`SELECT `+transcriptCols+` FROM transcripts ORDER BY created_at DESC`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.Transcript
	for rows.Next() {
		t, err := scanTranscript(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteTranscript(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM transcript_interactions WHERE transcript_id = ?`), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM transcripts WHERE id = ?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListTranscriptInteractions(ctx context.Context, transcriptID string) ([]*storage.TranscriptInteraction, error) {
	rows, err := s.db.QueryContext(ctx,
		s.bind(`SELECT `+transcriptInteractionCols+` FROM transcript_interactions WHERE transcript_id = ? ORDER BY sequence ASC`),
		transcriptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.TranscriptInteraction
	for rows.Next() {
		ti, err := scanTranscriptInteraction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ti)
	}
	return out, rows.Err()
}

func (s *Store) CreateSession(ctx context.Context, sess *storage.ReplaySession) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO replay_sessions (`+sessionCols+`)
                VALUES (?,?,?,?,?,?,?,?,?,?)`),
		sess.ID, sess.TenantID, sess.TranscriptID, sess.Name, sess.Status,
		sess.Cursor, b2i(sess.Auto), sess.CreatedAt, sess.UpdatedAt, sess.ClosedAt)
	if err != nil {
		return fmt.Errorf("insert replay session: %w", err)
	}
	return nil
}

func (s *Store) GetSession(ctx context.Context, id string) (*storage.ReplaySession, error) {
	row := s.db.QueryRowContext(ctx, s.bind(`SELECT `+sessionCols+` FROM replay_sessions WHERE id = ?`), id)
	sess, err := scanSession(row)
	if err != nil {
		return nil, err
	}
	var closed sql.NullString
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT closed_at FROM replay_sessions WHERE id = ?`), id).Scan(&closed); err == nil {
		sess.ClosedAt = closed.String
	}
	return sess, nil
}

func (s *Store) ListSessions(ctx context.Context, transcriptID string) ([]*storage.ReplaySession, error) {
	q := `SELECT ` + sessionCols + ` FROM replay_sessions`
	args := []any{}
	if transcriptID != "" {
		q += ` WHERE transcript_id = ?`
		args = append(args, transcriptID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.ReplaySession
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSession(ctx context.Context, sess *storage.ReplaySession) error {
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE replay_sessions SET tenant_id=?, transcript_id=?, name=?,
                status=?, cursor=?, auto=?, created_at=?, updated_at=?, closed_at=? WHERE id=?`),
		sess.TenantID, sess.TranscriptID, sess.Name, sess.Status, sess.Cursor, b2i(sess.Auto),
		sess.CreatedAt, sess.UpdatedAt, sess.ClosedAt, sess.ID)
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return storage.ErrNotFound
	}
	return nil
}

func (s *Store) CompareAndSwapCursor(ctx context.Context, sessionID string, expect, next int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE replay_sessions SET cursor=?, updated_at=?
                WHERE id=? AND cursor=?`),
		next, storage.NowUTC(), sessionID, expect)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) CreateExecution(ctx context.Context, e *storage.ReplayExecution) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO replay_executions (`+executionCols+`)
                VALUES (?,?,?,?,?,?,?,?)`),
		e.ID, e.SessionID, e.InteractionID, e.RequestHash, e.Status, e.StartedAt, e.CompletedAt, e.MismatchReason)
	if err != nil {
		return fmt.Errorf("insert execution: %w", err)
	}
	return nil
}

func (s *Store) UpdateExecution(ctx context.Context, e *storage.ReplayExecution) error {
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE replay_executions SET interaction_id=?, request_hash=?,
                status=?, started_at=?, completed_at=?, mismatch_reason=? WHERE id=?`),
		e.InteractionID, e.RequestHash, e.Status, e.StartedAt, e.CompletedAt, e.MismatchReason, e.ID)
	if err != nil {
		return fmt.Errorf("update execution: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return storage.ErrNotFound
	}
	return nil
}

func (s *Store) ListExecutions(ctx context.Context, sessionID string) ([]*storage.ReplayExecution, error) {
	rows, err := s.db.QueryContext(ctx,
		s.bind(`SELECT `+executionCols+` FROM replay_executions WHERE session_id = ? ORDER BY started_at ASC, id ASC`),
		sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*storage.ReplayExecution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

var _ storage.Store = (*Store)(nil)
