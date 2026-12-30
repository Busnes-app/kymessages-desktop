package store

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func open(t *testing.T, dir string, key []byte) *Files {
	t.Helper()
	f, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFiles(t *testing.T) {
	dir := t.TempDir() + "/account"
	key, _ := NewKey()
	f := open(t, dir, key)
	if v, err := f.Get("a"); v != nil || err != nil {
		t.Fatal(v, err)
	}
	for _, v := range []string{"one", "two"} {
		if err := f.Put("a", []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := open(t, dir, key).Get("a"); string(v) != "two" || err != nil {
		t.Fatal(string(v), err)
	}
	// A sealed file does not open under another name.
	raw, _ := os.ReadFile(f.path("a"))
	_ = os.WriteFile(f.path("b"), raw, 0o600)
	if _, err := f.Get("b"); !errors.Is(err, ErrDamaged) {
		t.Errorf("a swapped file opened: %v", err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("directory mode %v", st.Mode())
	}
	if err := f.Clear(); err != nil {
		t.Fatal(err)
	}
	if v, err := f.Get("a"); v != nil || err != nil {
		t.Fatal(v, err)
	}
}

func TestJournal(t *testing.T) {
	dir := t.TempDir()
	key, _ := NewKey()
	f := open(t, dir, key)
	for _, r := range []string{"1", "2", "3"} {
		if err := f.Append("log", []byte(r)); err != nil {
			t.Fatal(err)
		}
	}
	path := f.path("log")
	whole, _ := os.ReadFile(path)
	// A crash in the last write loses only that record.
	for _, cut := range []int{1, 5, len(whole)/3 - 1} {
		_ = os.WriteFile(path, whole[:len(whole)-cut], 0o600)
		g := open(t, dir, key)
		if recs, err := g.Records("log"); len(recs) != 2 || err != nil {
			t.Fatalf("cut %d: %d records, %v", cut, len(recs), err)
		}
		if err := g.Append("log", []byte("again")); err != nil {
			t.Fatal(err)
		}
		if recs, err := open(t, dir, key).Records("log"); len(recs) != 3 || string(recs[2]) != "again" || err != nil {
			t.Fatalf("cut %d: after appending %q, %v", cut, recs, err)
		}
	}
	// A changed or moved record is damage, not a crash.
	n := len(whole) / 3
	flipped := append([]byte{}, whole...)
	flipped[10] ^= 1
	swapped := append(append(append([]byte{}, whole[n:2*n]...), whole[:n]...), whole[2*n:]...)
	for _, bad := range [][]byte{flipped, swapped, whole[n:]} {
		_ = os.WriteFile(path, bad, 0o600)
		if _, err := open(t, dir, key).Records("log"); !errors.Is(err, ErrDamaged) {
			t.Errorf("damaged journal opened: %v", err)
		}
		if err := open(t, dir, key).Append("log", nil); err == nil {
			t.Error("appended to a damaged journal")
		}
	}
}

// A damaged length is not a cut-off tail while its own record or anything after it is whole.
func TestJournalWithADamagedLength(t *testing.T) {
	dir := t.TempDir()
	key, _ := NewKey()
	f := open(t, dir, key)
	path := f.path("log")
	var starts []int
	for _, r := range []string{"one", "the second", "3", "number four", "5"} {
		raw, _ := os.ReadFile(path)
		starts = append(starts, len(raw))
		if err := f.Append("log", []byte(r)); err != nil {
			t.Fatal(err)
		}
	}
	whole, _ := os.ReadFile(path)
	damage := func(at int, records ...int) []byte {
		data := bytes.Clone(whole)
		for _, i := range records {
			data[starts[i]+at] ^= 0x40 // at 1, the length is now far more than the file
		}
		return data
	}
	both := damage(1, 1)
	both[starts[1]+10] ^= 1
	cases := map[string][]byte{
		"first":                      damage(1, 0),
		"middle":                     damage(1, 2),
		"middle, and the next too":   damage(1, 1, 2),
		"all but the last":           damage(1, 0, 1, 2, 3),
		"middle, with its record":    both,
		"last":                       damage(1, 4),
		"middle, then a cut one":     damage(1, 3)[:len(whole)-3],
		"middle, then two, one cut":  damage(1, 2)[:len(whole)-3],
		"last, then much of nothing": append(damage(1, 4), make([]byte, 5000)...),
		"longer than any record":     append(append(bytes.Clone(whole), 0, 0x40, 0, 0), make([]byte, maxTail+1)...),
	}
	for name, bad := range cases {
		_ = os.WriteFile(path, bad, 0o600)
		if recs, err := open(t, dir, key).Records("log"); !errors.Is(err, ErrDamaged) || recs != nil {
			t.Errorf("%s: %d records, %v", name, len(recs), err)
		}
		if err := open(t, dir, key).Append("log", nil); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: appended: %v", name, err)
		}
		if now, _ := os.ReadFile(path); !bytes.Equal(now, bad) {
			t.Errorf("%s: the journal went from %d to %d bytes", name, len(bad), len(now))
		}
	}
	// A long record that a crash cut is dropped too, and soon.
	_ = os.WriteFile(path, append(append(bytes.Clone(whole), 0, 0x40, 0, 0), bytes.Repeat([]byte{0, 0, 1}, maxTail/3)...), 0o600)
	if recs, err := open(t, dir, key).Records("log"); len(recs) != 5 || err != nil {
		t.Errorf("a long record cut off: %d records, %v", len(recs), err)
	}
	// Every place a crash can cut the last record.
	for size := starts[4]; size < len(whole); size++ {
		_ = os.WriteFile(path, whole[:size], 0o600)
		if recs, err := open(t, dir, key).Records("log"); len(recs) != 4 || err != nil {
			t.Fatalf("cut at %d of %d: %d records, %v", size, len(whole), len(recs), err)
		}
	}
}
