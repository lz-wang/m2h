package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestJournalLifecycle(t *testing.T) {
	ctx := t.Context()
	s := openMigrated(t)
	root, err := s.EnsureDocumentRoot(ctx, t.TempDir(), RootKindDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if prev, e := s.Replay(ctx, root, "alice", "key", "hash"); prev != nil || e != nil {
		t.Fatal(e)
	}
	apply := func(c Change, key string, success bool) Change {
		t.Helper()
		o := Operation{Root: root, Actor: "alice", Changes: []Change{c}}
		if e := s.Prepare(ctx, &o, key, "hash"); e != nil {
			t.Fatal(e)
		}
		if e := s.Finish(ctx, &o, success); e != nil {
			t.Fatal(e)
		}
		if e := s.Finish(ctx, &o, success); e == nil {
			t.Fatal("finished twice")
		}
		return o.Changes[0]
	}
	a := apply(Change{Action: "create", Path: "a.md", Hash: "a", Content: []byte("a")}, "key", true)
	if _, e := s.LoadChange(ctx, "unknown", a.Revision, "committed"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
	if o, e := s.Replay(ctx, root, "alice", "key", "hash"); e != nil || o.Changes[0].Revision != a.Revision {
		t.Fatal(o, e)
	}
	if _, e := s.Replay(ctx, root, "alice", "key", "other"); e == nil {
		t.Fatal("accepted different body")
	}
	apply(Change{Action: "update", Path: "a.md", Before: "a", Hash: "b"}, "", true)
	apply(Change{Action: "move", Path: "a.md", To: "b.md", Before: "b", Hash: "b"}, "", true)
	apply(Change{Action: "delete", Path: "b.md", Before: "b"}, "failed", false)
	if _, e := s.Replay(ctx, root, "alice", "failed", "hash"); e == nil {
		t.Fatal("replayed rollback")
	}
	if h, e := s.Log(ctx, LogQuery{Root: root, Path: "b.md", State: "committed"}); e != nil || len(h) != 3 {
		t.Fatal(h, e)
	}
	deleted := apply(Change{Action: "delete", Path: "b.md", Original: []byte("b"), Before: "b"}, "", true)
	if h, e := s.Log(ctx, LogQuery{Root: root, Trash: true}); e != nil || len(h) != 1 || h[0].Changes[0].Revision != deleted.Revision {
		t.Fatal(h, e)
	}
	if c, e := s.LoadChange(ctx, root, deleted.Revision, "committed"); e != nil || !c.Trash || string(c.Original) != "b" {
		t.Fatal(c, e)
	}
	wrong := deleted
	wrong.Trash = false
	if _, err = s.Purge(ctx, root, "alice", []Change{a, wrong}); err == nil {
		t.Fatal("deleted trash without selection")
	}
	if _, err = s.LoadChange(ctx, root, a.Revision, "committed"); err != nil {
		t.Fatal("partial purge", err)
	}
	id, e := s.Purge(ctx, root, "alice", []Change{a})
	if e != nil || id == "" {
		t.Fatal(id, e)
	}
	if _, err = s.LoadChange(ctx, root, a.Revision, "committed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if _, err = s.Purge(ctx, root, "alice", []Change{a}); err == nil {
		t.Fatal("purged twice")
	}
	if h, e := s.Log(ctx, LogQuery{Root: root, ID: id}); e != nil || len(h) != 1 || h[0].Changes[0].From != a.Revision {
		t.Fatal(h, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.Purge(cancelled, root, "alice", []Change{a}); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err = s.Log(cancelled, LogQuery{Root: root}); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err = s.Replay(cancelled, root, "alice", "key", "hash"); err == nil {
		t.Fatal("ignored cancellation")
	}
	if s.Prepare(cancelled, &Operation{}, "", "") == nil || s.Finish(cancelled, &Operation{}, true) == nil {
		t.Fatal("ignored cancellation")
	}
	apply(Change{Action: "restore", Path: "b.md", Hash: "b", From: deleted.Revision}, "", true)
	if h, e := s.Log(ctx, LogQuery{Root: root, Trash: true}); e != nil || len(h) != 0 {
		t.Fatal(h, e)
	}
}
