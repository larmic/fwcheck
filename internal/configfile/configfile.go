// Package configfile reads and writes fwcheck's configuration file, by default
// /etc/fwcheck/fwcheck.env: one FWCHECK_*=value per line, the same names as the environment
// variables. Lines starting with # are comments; a value may be in single or double quotes.
//
// It holds secrets (the UniFi API key, the MQTT password), so it is written readable by its owner
// only. Writing keeps every line it does not change, comments included.
package configfile

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// DefaultPath is where fwcheck looks for its configuration.
const DefaultPath = "/etc/fwcheck/fwcheck.env"

var keyPattern = regexp.MustCompile(`^FWCHECK_[A-Z0-9_]+$`)

// Read returns the values of the file at path. A missing file is no error: it reads as empty.
func Read(path string) (map[string]string, error) {
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return Parse(path, data)
}

// Parse reads the lines of a configuration file; name is used in errors.
func Parse(name string, data []byte) (map[string]string, error) {
	values := make(map[string]string)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		key, value, ok, err := parseLine(sc.Text())
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, n, err)
		}
		if ok {
			values[key] = value
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return values, nil
}

// parseLine returns the key and value of a line; ok is false for a comment or an empty line.
func parseLine(line string) (key, value string, ok bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	key, value, found := strings.Cut(line, "=")
	key = strings.TrimSpace(key)
	if !found || !keyPattern.MatchString(key) {
		return "", "", false, fmt.Errorf("want FWCHECK_NAME=value, got %q", line)
	}
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return key, value, true, nil
}

// Update sets the values of set and removes the keys of unset in the file at path, keeping every
// other line. Keys that are new are appended. The file is replaced atomically; its directory is
// created if needed. With gid < 0 only its owner can read it (0600). Otherwise the group gid can
// read it too (0640): run with sudo, that is the group of the person who called sudo, so they can
// use the configuration without sudo, and nobody else can.
func Update(path string, set map[string]string, unset []string, gid int) error {
	for key, value := range set {
		if !keyPattern.MatchString(key) {
			return fmt.Errorf("%q is not a name like FWCHECK_NAME", key)
		}
		if strings.ContainsAny(value, "\n\r") {
			return fmt.Errorf("%s: a value cannot span lines", key)
		}
	}
	data, err := readFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if _, err := Parse(path, data); err != nil {
		return err
	}

	var out []string
	written := make(map[string]bool)
	if len(data) == 0 {
		out = append(out, "# fwcheck configuration: FWCHECK_NAME=value, see `fwcheck help config`. Written by fwcheck config.")
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		key, _, ok, _ := parseLine(line)
		switch {
		case !ok:
			out = append(out, line)
		case slices.Contains(unset, key):
		case hasKey(set, key):
			if !written[key] {
				out = append(out, key+"="+quote(set[key]))
				written[key] = true
			}
		default:
			out = append(out, line)
		}
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		if !written[key] {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		out = append(out, key+"="+quote(set[key]))
	}
	return write(path, []byte(strings.Join(out, "\n")+"\n"), gid)
}

// mkdir creates the directory of the file if it is missing. Its group is gid, like the file's: a
// file the group may read is no use in a directory the group may not enter. An existing directory
// is left as it is (the package of fwcheck installs /etc/fwcheck with 0755).
func mkdir(dir string, gid int) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if gid >= 0 {
		if err := os.Chown(dir, -1, gid); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return nil
}

// readFile reads the file at path, through its directory like the rest of fwcheck reads files.
func readFile(path string) ([]byte, error) {
	return fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path))
}

func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// quote puts a value in quotes when spaces or a leading # or quote would change how it reads.
func quote(v string) string {
	if v == "" || strings.ContainsAny(v, " \t#'\"") {
		if !strings.Contains(v, "'") {
			return "'" + v + "'"
		}
		return `"` + v + `"`
	}
	return v
}

func write(path string, data []byte, gid int) (err error) {
	dir := filepath.Dir(path)
	if err := mkdir(dir, gid); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", path, err), f.Close())
	}
	mode := os.FileMode(0o600)
	if gid >= 0 {
		mode = 0o640
		if err := f.Chown(-1, gid); err != nil {
			return errors.Join(fmt.Errorf("write %s: %w", path, err), f.Close())
		}
	}
	if err := f.Chmod(mode); err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", path, err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
