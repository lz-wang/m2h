package store

import (
	"context"
	"fmt"
)

// migration is one schema step. All statements of a step apply inside a
// single transaction together with the version bookkeeping, so a database
// is always at exactly one known version.
type migration struct {
	version    int
	statements []string
}

// migrations lists every schema step in order. Version N must only depend
// on the schema left behind by version N-1.
//
// Ruling (recorded in the plan ledger): the plan's sessions table carried
// principal_id/provider columns, but the session library's store contract
// only commits (token, blob, expiry); the principal and provider travel
// inside the signed session payload and are enforced by the auth
// middleware instead, so the columns are dropped from v1.
var migrations = []migration{
	{
		version: 1,
		statements: []string{
			`CREATE TABLE sessions (
				id_hash TEXT PRIMARY KEY,
				data BLOB NOT NULL,
				created_at INTEGER NOT NULL,
				expires_at INTEGER NOT NULL
			)`,
			`CREATE TABLE document_roots (
				id TEXT PRIMARY KEY,
				canonical_path TEXT NOT NULL UNIQUE,
				root_kind TEXT NOT NULL,
				created_at INTEGER NOT NULL
			)`,
		},
	},
	{
		version: 2,
		statements: []string{
			`CREATE TABLE annotations (
				id TEXT PRIMARY KEY,
				root_id TEXT NOT NULL,
				document_path TEXT NOT NULL,
				author_id TEXT NOT NULL,
				author_name TEXT NOT NULL,
				quote_exact TEXT NOT NULL,
				quote_prefix TEXT NOT NULL DEFAULT '',
				quote_suffix TEXT NOT NULL DEFAULT '',
				position_start INTEGER NOT NULL,
				position_end INTEGER NOT NULL,
				heading_id TEXT,
				tab_id TEXT,
				block_hint TEXT,
				document_hash TEXT NOT NULL,
				selector_version INTEGER NOT NULL DEFAULT 1,
				comment TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				FOREIGN KEY (root_id) REFERENCES document_roots(id)
			)`,
			`CREATE INDEX idx_annotations_document
				ON annotations(root_id, document_path, created_at)`,
			`CREATE INDEX idx_annotations_author ON annotations(author_id)`,
		},
	},
	{
		version: 3,
		statements: []string{
			`CREATE TABLE api_tokens (
				id TEXT PRIMARY KEY,
				secret_hash TEXT NOT NULL UNIQUE,
				name TEXT NOT NULL,
				kind TEXT NOT NULL,
				owner_id TEXT NOT NULL,
				scope_json TEXT NOT NULL,
				document_hash TEXT,
				created_at INTEGER NOT NULL,
				expires_at INTEGER NOT NULL,
				last_used_at INTEGER,
				revoked_at INTEGER
			)`,
			`CREATE INDEX idx_tokens_owner ON api_tokens(owner_id, created_at)`,
		},
	},
	{
		// owner_name carries the username a token's authorization is
		// re-checked against (the id alone is not reversible for LDAP
		// uuid identities). Rows whose username cannot be recovered keep
		// the empty marker and fail closed at authorization time.
		version: 4,
		statements: []string{
			`ALTER TABLE api_tokens ADD COLUMN owner_name TEXT NOT NULL DEFAULT ''`,
			`UPDATE api_tokens SET owner_name = substr(owner_id, 7)
				WHERE owner_name = '' AND owner_id LIKE 'local:%'`,
		},
	},
	{
		version: 5,
		statements: []string{
			`ALTER TABLE annotations ADD COLUMN color TEXT NOT NULL DEFAULT 'blue'
				CHECK (color IN ('blue', 'green', 'amber'))`,
		},
	},
	{
		version: 6,
		statements: []string{
			`ALTER TABLE annotations RENAME COLUMN color TO previous_color`,
			`ALTER TABLE annotations ADD COLUMN color TEXT NOT NULL DEFAULT 'amber'
				CHECK (color IN ('amber', 'green', 'red', 'purple', 'blue'))`,
			`UPDATE annotations SET color = previous_color`,
			`ALTER TABLE annotations DROP COLUMN previous_color`,
		},
	},
	{
		version: 7,
		statements: []string{
			`CREATE TABLE document_shares (
				id TEXT PRIMARY KEY,
				owner_id TEXT NOT NULL,
				owner_name TEXT NOT NULL,
				root_id TEXT NOT NULL REFERENCES document_roots(id),
				document_path TEXT NOT NULL,
				created_at INTEGER NOT NULL,
				expires_at INTEGER NOT NULL,
				UNIQUE (owner_id, root_id, document_path)
			)`,
		},
	},
	{version: 8, statements: []string{`ALTER TABLE annotations ADD COLUMN resolved INTEGER NOT NULL DEFAULT 0`}},
	{version: 9, statements: []string{
		`CREATE TABLE kb_operations (
 id TEXT PRIMARY KEY, root_id TEXT NOT NULL REFERENCES document_roots(id),
 actor TEXT NOT NULL, created INTEGER NOT NULL, state TEXT NOT NULL,
 request_id TEXT, fingerprint TEXT NOT NULL, UNIQUE(root_id,actor,request_id))`,
		`CREATE TABLE kb_changes (
 revision TEXT PRIMARY KEY, operation TEXT NOT NULL REFERENCES kb_operations(id),
 action TEXT NOT NULL, path TEXT NOT NULL, destination TEXT NOT NULL,
 old_hash TEXT NOT NULL, new_hash TEXT NOT NULL, mode INTEGER NOT NULL,
 original BLOB, content BLOB, restored_from TEXT NOT NULL, trash INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX kb_by_operation ON kb_changes(operation)`,
		`CREATE INDEX kb_by_root ON kb_operations(root_id,created)`,
	}},
}

// latestVersion is the highest schema version this build understands.
func latestVersion() int {
	return migrations[len(migrations)-1].version
}

// Version reports the database's current schema version (0 for a fresh
// database with no migrations applied).
func (store *Store) Version(ctx context.Context) (int, error) {
	if _, err := store.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY
	)`); err != nil {
		return 0, fmt.Errorf("prepare schema migrations table: %w", err)
	}
	var version int
	if err := store.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// Migrate brings the database up to the latest schema version, applying
// each pending step in its own transaction. A database created by a newer
// build is refused rather than downgraded.
func (store *Store) Migrate(ctx context.Context) error {
	current, err := store.Version(ctx)
	if err != nil {
		return err
	}
	latest := latestVersion()
	if current > latest {
		return fmt.Errorf("database schema version %d is newer than this build supports (%d); upgrade m2h", current, latest)
	}
	for _, step := range migrations {
		if step.version <= current {
			continue
		}
		if err := store.apply(ctx, step); err != nil {
			return fmt.Errorf("migrate to schema version %d: %w", step.version, err)
		}
	}
	return nil
}

func (store *Store) apply(ctx context.Context, step migration) error {
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = transaction.Rollback() }()
	for _, statement := range step.statements {
		if _, err := transaction.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply %q: %w", summarize(statement), err)
		}
	}
	if _, err := transaction.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, step.version); err != nil {
		return err
	}
	return transaction.Commit()
}

func summarize(statement string) string {
	if len(statement) > 40 {
		return statement[:40]
	}
	return statement
}
