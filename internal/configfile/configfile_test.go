package configfile

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	if got, err := Read(filepath.Join(dir, "missing.env")); err != nil || len(got) != 0 {
		t.Errorf("a missing file = %v, %v; want empty", got, err)
	}
	path := filepath.Join(dir, "fwcheck.env")
	content := "# comment\n\nFWCHECK_MQTT_URL=mqtt://ha:1883\n  FWCHECK_MQTT_PASSWORD = 'a b#c' \nFWCHECK_RUN_TIMEOUT=\"5s\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha:1883", "FWCHECK_MQTT_PASSWORD": "a b#c", "FWCHECK_RUN_TIMEOUT": "5s"}
	if len(got) != len(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, line := range []string{"no equals sign", "PATH=/bin", "fwcheck_x=1", "export FWCHECK_X=1"} {
		if _, err := Parse("f.env", []byte("# ok\n"+line+"\n")); err == nil || !strings.HasPrefix(err.Error(), "f.env:2: ") {
			t.Errorf("%q: err = %v, want one naming line 2", line, err)
		}
	}
}

func TestUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "etc", "fwcheck.env")

	if err := Update(path, map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha:1883", "FWCHECK_MQTT_PASSWORD": "pa ss"}, nil, -1); err != nil {
		t.Fatal(err)
	}
	data, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "FWCHECK_MQTT_PASSWORD='pa ss'\nFWCHECK_MQTT_URL=mqtt://ha:1883\n"; !strings.HasPrefix(string(data), "# fwcheck configuration") || !strings.HasSuffix(string(data), want) {
		t.Errorf("new file:\n%s", data)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v; want 0600, it holds secrets", info.Mode().Perm(), err)
	}

	// a file someone edited: comments and other lines stay, values change in place
	edited := "# my notes\nFWCHECK_INTERNET_HOST=example.org\nFWCHECK_MQTT_URL=mqtt://old\n\nFWCHECK_MQTT_PASSWORD=x\n"
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha:1883", "FWCHECK_MQTT_USERNAME": "fwcheck", "FWCHECK_X": ""}, []string{"FWCHECK_MQTT_PASSWORD"}, -1); err != nil {
		t.Fatal(err)
	}
	data, err = readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "# my notes\nFWCHECK_INTERNET_HOST=example.org\nFWCHECK_MQTT_URL=mqtt://ha:1883\n\nFWCHECK_MQTT_USERNAME=fwcheck\nFWCHECK_X=''\n"
	if string(data) != want {
		t.Errorf("updated file:\n%s\nwant:\n%s", data, want)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Errorf("directory has %v, want only the file (no temporary leftovers)", entries)
	}
}

func TestUpdateErrors(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.env")
	if err := os.WriteFile(broken, []byte("nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		set     map[string]string
		wantErr string
	}{
		{"bad name", filepath.Join(dir, "a.env"), map[string]string{"PATH": "x"}, `"PATH" is not a name like FWCHECK_NAME`},
		{"value over two lines", filepath.Join(dir, "a.env"), map[string]string{"FWCHECK_X": "a\nb"}, "a value cannot span lines"},
		{"a file that cannot be read as configuration", broken, map[string]string{"FWCHECK_X": "1"}, "broken.env:1:"},
		{"a path below a file", filepath.Join(broken, "sub", "a.env"), map[string]string{"FWCHECK_X": "1"}, "not a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Update(tt.path, tt.set, nil, -1); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{"plain": "plain", "a b": "'a b'", "#x": "'#x'", "it's": `"it's"`, "": "''"} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestUpdateGroup(t *testing.T) {
	// another group of ours than the default one shows that fwcheck sets it, not the system
	gid := os.Getgid()
	if groups, err := os.Getgroups(); err == nil {
		for _, g := range groups {
			if g != gid {
				gid = g
				break
			}
		}
	}
	path := filepath.Join(t.TempDir(), "etc", "fwcheck", "fwcheck.env")
	if err := Update(path, map[string]string{"FWCHECK_X": "1"}, nil, gid); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		path string
		mode os.FileMode
	}{{path, 0o640}, {filepath.Dir(path), 0o750}} {
		info, err := os.Stat(p.path)
		if err != nil || info.Mode().Perm() != p.mode {
			t.Fatalf("%s: mode = %v, %v; want %v", p.path, info.Mode().Perm(), err, p.mode)
		}
		// the group must be able to enter the directory fwcheck created, or it cannot read the file
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Gid) != gid {
			t.Errorf("%s: group = %d, want %d", p.path, st.Gid, gid)
		}
	}
}
