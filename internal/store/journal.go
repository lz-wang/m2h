package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Operation and Change form the durable undo journal. The entry without
// a final state is committed before any document is replaced.
type Operation struct {
	ID      string   `json:"id"`
	Root    string   `json:"rootId"`
	Actor   string   `json:"actor"`
	Created int64    `json:"created"`
	State   string   `json:"state"`
	Changes []Change `json:"changes"`
}

type Change struct {
	Revision string `json:"revision"`
	Action   string `json:"action"`
	Path     string `json:"path"`
	To       string `json:"to,omitempty"`
	Before   string `json:"before,omitempty"`
	Hash     string `json:"hash,omitempty"`
	From     string `json:"restoredFrom,omitempty"`
	Purged   bool   `json:"purged,omitempty"`
	Trash    bool   `json:"trash,omitempty"`
	Bytes    int64  `json:"bytes,omitempty"`
	Mode     uint32 `json:"-"`
	Original []byte `json:"-"`
	Content  []byte `json:"-"`
}

func (s *Store) Prepare(ctx context.Context, op *Operation, key, digest string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op.ID = rand.Text()
	op.Created = time.Now().UnixMilli()
	op.State = "pending"
	_, err = tx.ExecContext(ctx, `INSERT INTO kb_operations(id,root_id,actor,created,state,request_id,fingerprint)
 VALUES(?,?,?,?,?,nullif(?,''),?)`, op.ID, op.Root, op.Actor, op.Created, op.State, key, digest)
	if err != nil {
		return err
	}
	for i := range op.Changes {
		c := &op.Changes[i]
		c.Revision = rand.Text()
		_, err = tx.ExecContext(ctx, `INSERT INTO kb_changes(revision,operation,action,path,destination,old_hash,new_hash,mode,original,content,restored_from)
 VALUES(?,?,?,?,?,?,?,?,?,?,?)`, c.Revision, op.ID, c.Action, c.Path, c.To, c.Before, c.Hash, c.Mode, c.Original, c.Content, c.From)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Finish(ctx context.Context, op *Operation, commit bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	state := "rolled_back"
	if commit {
		state = "committed"
	}
	res, err := tx.ExecContext(ctx, `UPDATE kb_operations SET state=? WHERE id=? AND state='pending'`, state, op.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("missing pending operation")
	}
	if !commit {
		_, err = tx.ExecContext(ctx, `UPDATE kb_changes SET original=NULL,content=NULL WHERE operation=?`, op.ID)
		if err != nil {
			return err
		}
	} else {
		for i := range op.Changes {
			c := &op.Changes[i]
			if err = associate(ctx, tx, op.Root, c); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	op.State = state
	return nil
}

// Retire path grants on both sides of a move. No future occupant inherits
// the previous document's shares or credentials.
func associate(ctx context.Context, tx *sql.Tx, root string, c *Change) error {
	source, target := c.Path, c.To
	if c.Action == "delete" {
		target = ":trash/" + c.Revision
		c.Trash = true
		if _, err := tx.ExecContext(ctx, "UPDATE kb_changes SET trash=1 WHERE revision=?", c.Revision); err != nil {
			return err
		}
	} else if c.From != "" {
		source, target = ":trash/"+c.From, c.Path
		res, err := tx.ExecContext(ctx, `UPDATE kb_changes SET trash=0 WHERE revision=? AND trash=1`, c.From)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errors.New("trash record unavailable")
		}
	} else if target == "" && c.Before != "" {
		return nil
	}
	for _, p := range []string{c.Path, c.To} {
		if p == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM document_shares WHERE root_id=? AND document_path=?", root, p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET revoked_at=? WHERE revoked_at IS NULL
 AND json_valid(scope_json) AND json_extract(scope_json,'$.resource.rootId')=?
 AND json_extract(scope_json,'$.resource.path')=?`, time.Now().UnixMilli(), root, p); err != nil {
			return err
		}
	}
	if target != "" {
		_, err := tx.ExecContext(ctx, `UPDATE annotations SET document_path=? WHERE root_id=? AND document_path=?`, target, root, source)
		return err
	}
	return nil
}

type LogQuery struct {
	Root, ID, Actor, Path, State string
	Trash                        bool
}

// Log returns metadata only. History follows moves backwards, stopping at
// creation, so reusing a name cannot splice two documents' histories.
func (s *Store) Log(ctx context.Context, q LogQuery) ([]Operation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT o.id,o.root_id,o.actor,o.created,o.state,
 c.revision,c.action,c.path,c.destination,c.old_hash,c.new_hash,c.restored_from,c.trash,
 c.original IS NULL AND c.content IS NULL,coalesce(length(c.original),0)+coalesce(length(c.content),0)
 FROM kb_operations o JOIN kb_changes c ON c.operation=o.id
 WHERE o.root_id=? AND (?='' OR o.id=?) AND (?='' OR o.state=?)
 AND (?=0 OR c.trash=1) ORDER BY o.rowid DESC,c.rowid`, q.Root, q.ID, q.ID, q.State, q.State, q.Trash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Operation{}
	for rows.Next() {
		var o Operation
		var c Change
		if err = rows.Scan(&o.ID, &o.Root, &o.Actor, &o.Created, &o.State, &c.Revision, &c.Action, &c.Path, &c.To, &c.Before, &c.Hash, &c.From, &c.Trash, &c.Purged, &c.Bytes); err != nil {
			return nil, err
		}
		done := false
		if q.Path != "" {
			if c.Path != q.Path && c.To != q.Path {
				continue
			}
			if o.State == "committed" && c.Action != "purge" {
				if c.To == q.Path {
					q.Path = c.Path
				}
				done = c.Before == ""
			}
		}
		if q.Actor == "" || q.Actor == o.Actor {
			if len(out) == 0 || out[len(out)-1].ID != o.ID {
				out = append(out, o)
			}
			last := &out[len(out)-1]
			last.Changes = append(last.Changes, c)
		}
		if done {
			break
		}
	}
	return out, rows.Err()
}

func (s *Store) Replay(ctx context.Context, root, actor, key, digest string) (*Operation, error) {
	var id, original string
	err := s.db.QueryRowContext(ctx, `SELECT id,fingerprint FROM kb_operations WHERE root_id=? AND actor=? AND request_id=?`, root, actor, key).Scan(&id, &original)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if digest != original {
		return nil, errors.New("request ID already used with different content")
	}
	ops, err := s.Log(ctx, LogQuery{Root: root, ID: id})
	if err != nil || len(ops) != 1 || ops[0].State != "committed" {
		return nil, fmt.Errorf("operation %s did not complete", id)
	}
	return &ops[0], nil
}

// LoadChange never looks up a revision outside its root.
func (s *Store) LoadChange(ctx context.Context, root, revision, state string) (Change, error) {
	var c Change
	c.Revision = strings.TrimSuffix(revision, "~")
	err := s.db.QueryRowContext(ctx, `SELECT action,path,destination,old_hash,new_hash,mode,original,content,restored_from,trash
 FROM kb_changes c JOIN kb_operations o ON o.id=c.operation
 WHERE revision=? AND root_id=? AND state=? AND (original IS NOT NULL OR content IS NOT NULL)`, c.Revision, root, state).Scan(&c.Action, &c.Path, &c.To, &c.Before, &c.Hash, &c.Mode, &c.Original, &c.Content, &c.From, &c.Trash)
	return c, err
}

// Purge discards snapshot bytes, retains audit metadata, and never touches
// the current filesystem. All selected revisions belong to one root.
func (s *Store) Purge(ctx context.Context, root, actor string, changes []Change) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id := rand.Text()
	_, err = tx.ExecContext(ctx, `INSERT INTO kb_operations(id,root_id,actor,created,state,fingerprint) VALUES(?,?,?,?,'committed','')`, id, root, actor, time.Now().UnixMilli())
	if err != nil {
		return "", err
	}
	for _, c := range changes {
		res, e := tx.ExecContext(ctx, `UPDATE kb_changes SET original=NULL,content=NULL,trash=0 WHERE revision=? AND trash=? AND (original IS NOT NULL OR content IS NOT NULL) AND operation IN (SELECT id FROM kb_operations WHERE root_id=? AND state='committed')`, c.Revision, c.Trash, root)
		if e != nil {
			return "", e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return "", errors.New("purge selection changed")
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM annotations WHERE root_id=? AND document_path=?", root, ":trash/"+c.Revision); e != nil {
			return "", e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO kb_changes(revision,operation,action,path,destination,old_hash,new_hash,mode,restored_from) VALUES(?,?,'purge',?,'','','',0,?)`, rand.Text(), id, c.Path, c.Revision); e != nil {
			return "", e
		}
	}
	return id, tx.Commit()
}
