package filekit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func zeros(n int) []byte { return make([]byte, n) }

var (
	errNotJSON = errors.New("not one JSON value")
	errVersion = errors.New("version is not 1")
)

func jsonValid(b []byte) error {
	if len(bytes.TrimSpace(b)) == 0 || !json.Valid(b) {
		return errNotJSON
	}
	return nil
}

func versionOne(b []byte) error {
	var v struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(b, &v) != nil {
		return errNotJSON
	}
	if v.Version != 1 {
		return errVersion
	}
	return nil
}

var (
	v1  = []byte(`{"version":1,"n":1}`)
	v1b = []byte(`{"version":1,"n":2}`)
	v2  = []byte(`{"version":2}`)
	cut = []byte(`{"version":1,`)
)

func bads(t *testing.T, p string) []string {
	t.Helper()
	m, err := filepath.Glob(p + ".bad-*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestKeep(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		file, bak []byte
		valid     Valid
		wantBak   []byte
		wantBad   []byte
		wantWhy   string
	}{
		{"a valid file becomes the .bak", v1, nil, nil, v1, nil, ""},
		{"a valid file replaces an older .bak", v1b, v1, nil, v1b, nil, ""},
		{"a file not there needs nothing", nil, v1, nil, v1, nil, ""},
		{"a bad file is copied aside and the .bak left", zeros(10783), v1, nil, v1, zeros(10783), "10783 bytes, every one zero"},
		{"an empty file is copied aside", []byte{}, v1, nil, v1, []byte{}, "it is empty"},
		{"a file cut short is copied aside, told by the reader", cut, v1, nil, v1, cut, "not one JSON value"},

		{"a file that parses but the reader refuses is not the .bak", v2, v1, versionOne, v1, v2, "version is not 1"},
		{"the same, with no .bak yet", v2, nil, versionOne, nil, v2, "version is not 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "state.json")
			put(t, p, tc.file)
			put(t, Bak(p), tc.bak)
			valid := tc.valid
			if valid == nil {
				valid = jsonValid
			}
			aside, err := Keep(p, valid, 0o600, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(Bak(p)); tc.wantBak == nil {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf(".bak is there (%v), want none", err)
				}
			} else if got := read(t, Bak(p)); !bytes.Equal(got, tc.wantBak) {
				t.Errorf(".bak = %q, want %q", got, tc.wantBak)
			}
			kept := bads(t, p)
			if tc.wantBad == nil {
				if len(kept) != 0 || aside != (Aside{}) {
					t.Errorf("copies %v, aside %+v; want none", kept, aside)
				}
				return
			}
			wantPath := p + ".bad-20261010-120000"
			if len(kept) != 1 || kept[0] != wantPath || aside.Path != wantPath || aside.Why != tc.wantWhy {
				t.Fatalf("copies %v, aside %+v; want one at %s, why %q", kept, aside, wantPath, tc.wantWhy)
			}
			if got := read(t, wantPath); !bytes.Equal(got, tc.wantBad) {
				t.Errorf("the copy holds %d bytes, want %d", len(got), len(tc.wantBad))
			}
		})
	}
}

func TestKeepLeavesAnEqualBak(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	put(t, p, v1)
	put(t, Bak(p), v1)
	long := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(Bak(p), long, long); err != nil {
		t.Fatal(err)
	}
	if _, err := Keep(p, jsonValid, 0o600, time.Now()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(Bak(p))
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(long) {
		t.Errorf(".bak modified at %v, want it left at %v", fi.ModTime(), long)
	}
}

func TestKeepSameBadBytesOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	put(t, Bak(p), v1)
	put(t, p, zeros(10783))
	first, err := Keep(p, jsonValid, 0o600, time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	if err != nil || first.Path == "" {
		t.Fatalf("first Keep: %+v, %v", first, err)
	}
	again, err := Keep(p, jsonValid, 0o600, time.Date(2026, 10, 10, 12, 0, 5, 0, time.UTC))
	if err != nil || again != (Aside{}) {
		t.Fatalf("second Keep: %+v, %v; want no new copy", again, err)
	}
	if kept := bads(t, p); len(kept) != 1 {
		t.Fatalf("the same bad file kept twice: %v", kept)
	}
}

func TestKeepBadNames(t *testing.T) {
	p := filepath.Join(t.TempDir(), "logins.json")
	at := time.Date(2026, 10, 10, 12, 0, 0, 999_000_000, time.UTC)
	var got []string
	for i, b := range [][]byte{zeros(10), []byte(`{"half`), zeros(11)} {
		if i == 2 {
			at = at.Add(2 * time.Millisecond)
		}
		aside, err := keepBad(p, b, errNotJSON, at)
		if err != nil {
			t.Fatal(err)
		}
		if held := read(t, aside.Path); !bytes.Equal(held, b) {
			t.Fatalf("%s holds %q, want %q", aside.Path, held, b)
		}
		got = append(got, filepath.Base(aside.Path))
	}
	want := []string{"logins.json.bad-20261010-120000", "logins.json.bad-20261010-120000-2", "logins.json.bad-20261010-120001"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("kept as %v, want %v", got, want)
	}
}

func TestKeepBadOnceAcrossASecond(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "[x]")
	mkdir(t, dir)
	p := filepath.Join(dir, "logins.json")
	at := time.Date(2026, 10, 10, 22, 56, 1, 999_000_000, time.UTC)
	first, err := keepBad(p, zeros(10783), errNotJSON, at)
	if err != nil || first.Path == "" {
		t.Fatalf("first: %+v, %v", first, err)
	}
	again, err := keepBad(p, zeros(10783), errNotJSON, at.Add(2*time.Millisecond))
	if err != nil || again != (Aside{}) {
		t.Fatalf("again: %+v, %v; want no new copy", again, err)
	}
	other, err := keepBad(p, zeros(10784), errNotJSON, at.Add(2*time.Millisecond))
	if err != nil || other.Path == "" || other.Path == first.Path {
		t.Fatalf("a different bad file kept as %+v (%v)", other, err)
	}
	if got := names(t, dir); len(got) != 2 {
		t.Fatalf("directory holds %v, want the 2 copies", got)
	}
}

func TestKeepFailsWhenTheBadFileCantBeKept(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	put(t, p, zeros(64))
	readOnlyDir(t, dir)
	if _, err := Keep(p, jsonValid, 0o600, time.Now()); err == nil {
		t.Fatal("a bad file not kept, and the write let go on")
	}
}

func TestRead(t *testing.T) {
	tests := []struct {
		name      string
		file, bak []byte
		bakIsDir  bool
		valid     Valid
		want      []byte
		wantWhy   string
		wantErr   error
		errHas    string
	}{
		{name: "a valid file", file: v1, want: v1},
		{name: "a valid file is read, not the .bak", file: v1, bak: v1b, want: v1},

		{name: "every byte zero", file: zeros(10783), bak: v1, want: v1, wantWhy: "10783 bytes, every one zero"},
		{name: "empty", file: []byte{}, bak: v1, want: v1, wantWhy: "it is empty"},
		{name: "white space only", file: []byte("  \n"), bak: v1, want: v1, wantWhy: "it is empty"},

		{name: "cut short", file: cut, bak: v1, want: v1, wantWhy: "not one JSON value"},

		{name: "parses but the reader refuses", file: v2, bak: v1, valid: versionOne, want: v1, wantWhy: "version is not 1"},
		{name: "a .bak the reader refuses is no backup", file: zeros(8), bak: v2, valid: versionOne, wantErr: ErrUnreadable, errHas: "every one zero"},
		{name: "refused by the reader, and no .bak", file: v2, valid: versionOne, wantErr: ErrUnreadable, errHas: "state.json can't be read (version is not 1)"},
		{name: "bad, and the .bak bad too", file: zeros(8), bak: zeros(8), wantErr: ErrUnreadable, errHas: "state.json"},
		{name: "bad, and no .bak", file: zeros(8), wantErr: ErrUnreadable, errHas: "state.json"},
		{name: "bad, and the .bak cannot be read", file: cut, bakIsDir: true, wantErr: ErrUnreadable, errHas: "not one JSON value, and its backup can't be read"},

		{name: "not there, with a good .bak", bak: v1, wantErr: fs.ErrNotExist},
		{name: "not there", wantErr: fs.ErrNotExist},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "state.json")
			put(t, p, tc.file)
			put(t, Bak(p), tc.bak)
			if tc.bakIsDir {
				mkdir(t, Bak(p))
			}
			valid := tc.valid
			if valid == nil {
				valid = jsonValid
			}
			got, why, err := Read(p, valid)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}

				for _, e := range []error{ErrUnreadable, fs.ErrNotExist} {
					if errors.Is(err, e) != errors.Is(tc.wantErr, e) {
						t.Errorf("error = %v: errors.Is(_, %v) differs from errors.Is(%v, _)", err, e, tc.wantErr)
					}
				}
				if got != nil || why != "" || !strings.Contains(err.Error(), tc.errHas) {
					t.Errorf("got %q, why %q, error %q; want no data, no why, error with %q", got, why, err, tc.errHas)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tc.want) || why != tc.wantWhy {
				t.Errorf("Read = %q, why %q; want %q, why %q", got, why, tc.want, tc.wantWhy)
			}
		})
	}
}
