package files

import (
	"errors"
	"os"
	"testing"
)

func TestReplace(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	create := func() error { return Replace(root, "path", []byte("a"), 0640, false, nil) }
	if err := create(); err != nil {
		t.Fatal(err)
	}
	if err := create(); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	check := func(b []byte) bool { return string(b) == "a" }
	if err := Replace(root, "path", []byte("b"), 0640, true, check); err != nil {
		t.Fatal(err)
	}
	if err := Replace(root, "path", []byte("c"), 0640, true, check); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := Replace(root, "absent", nil, 0640, true, check); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := Replace(root, "no/file", nil, 0640, false, nil); err == nil {
		t.Fatal("absent directory")
	}
}
