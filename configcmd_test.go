package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/configfile"
	"github.com/larmic/fwcheck/internal/mqtt"
	testrun "github.com/larmic/fwcheck/internal/run"
)

func TestEnvWithFile(t *testing.T) {
	reads := 0
	read := func(path string) (map[string]string, error) {
		reads++
		if path != "/etc/other.env" {
			t.Errorf("read %s, want FWCHECK_CONFIG", path)
		}
		return map[string]string{"FWCHECK_MQTT_URL": "mqtt://file", "FWCHECK_RUN_TIMEOUT": "5s"}, nil
	}
	var warn bytes.Buffer
	getenv := envWithFile(env(map[string]string{"FWCHECK_CONFIG": "/etc/other.env", "FWCHECK_RUN_TIMEOUT": "9s"}), read, &warn)
	if got := getenv("FWCHECK_RUN_TIMEOUT"); got != "9s" {
		t.Errorf("FWCHECK_RUN_TIMEOUT = %q, want the environment to win", got)
	}
	if got := getenv("FWCHECK_MQTT_URL"); got != "mqtt://file" {
		t.Errorf("FWCHECK_MQTT_URL = %q, want the file's value", got)
	}
	if got := getenv("FWCHECK_MQTT_TOPIC"); got != "" || reads != 1 {
		t.Errorf("FWCHECK_MQTT_TOPIC = %q after %d reads, want empty and the file read once", got, reads)
	}

	unreadable := envWithFile(env(nil), func(string) (map[string]string, error) {
		return nil, &fs.PathError{Op: "read", Path: configfile.DefaultPath, Err: fs.ErrPermission}
	}, &warn)
	_, _ = unreadable("FWCHECK_A"), unreadable("FWCHECK_B")
	if strings.Count(warn.String(), "permission denied; its settings are not used") != 1 {
		t.Errorf("warnings = %q, want one", warn.String())
	}
}

func TestLoadRunConfigMQTT(t *testing.T) {
	tests := []struct {
		name    string
		vars    map[string]string
		want    *mqttConfig
		report  bool
		wantErr string
	}{
		{name: "not set: nothing is reported", vars: nil},
		{
			name: "plain, default port and topic",
			vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha.local", "FWCHECK_MQTT_USERNAME": "fwcheck", "FWCHECK_MQTT_PASSWORD": "pw"},
			want: &mqttConfig{Addr: "ha.local:1883", Username: "fwcheck", Password: "pw", Topic: "fwcheck"},
		},
		{
			name: "TLS with port and topic",
			vars: map[string]string{"FWCHECK_MQTT_URL": "mqtts://10.0.3.10:8884/", "FWCHECK_MQTT_TOPIC": "home/fwcheck"},
			want: &mqttConfig{Addr: "10.0.3.10:8884", TLS: true, Topic: "home/fwcheck"},
		},
		{name: "wrong scheme", vars: map[string]string{"FWCHECK_MQTT_URL": "http://ha"}, wantErr: "is not an mqtt:// or mqtts:// URL"},
		{name: "a user name in the URL", vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://fwcheck@ha"}, wantErr: "have their own variables"},
		{name: "password without user", vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_PASSWORD": "pw"}, wantErr: "needs FWCHECK_MQTT_USERNAME"},
		{name: "wildcard topic", vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_TOPIC": "fw/#"}, wantErr: "must not contain + or #"},
		{
			name: "report on",
			vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_REPORT": "on"},
			want: &mqttConfig{Addr: "ha:1883", Topic: "fwcheck"}, report: true,
		},
		{
			name: "report off",
			vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_REPORT": "off"},
			want: &mqttConfig{Addr: "ha:1883", Topic: "fwcheck"},
		},
		{name: "report without broker", vars: map[string]string{"FWCHECK_MQTT_REPORT": "on"}, wantErr: "FWCHECK_MQTT_URL is not set"},
		{name: "report yes", vars: map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_REPORT": "yes"}, wantErr: `"yes" is neither on nor off`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadRunConfig(env(tt.vars))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (cfg.MQTT == nil) != (tt.want == nil) || (cfg.MQTT != nil && *cfg.MQTT != *tt.want) {
				t.Errorf("MQTT = %+v, want %+v", cfg.MQTT, tt.want)
			}
			if cfg.Report != tt.report {
				t.Errorf("Report = %v, want %v", cfg.Report, tt.report)
			}
		})
	}
}

// fakePublish records what run sends, or fails with err.
func fakePublish(t *testing.T, err error) *[]mqtt.Message {
	t.Helper()
	var sent []mqtt.Message
	original := publish
	t.Cleanup(func() { publish = original })
	publish = func(_ context.Context, opts mqtt.Options, msgs []mqtt.Message) error {
		if opts.Addr != "ha:1883" || opts.Username != "fwcheck" || opts.ClientID != "fwcheck-fwcheck" {
			t.Errorf("options = %+v", opts)
		}
		sent = append(sent, msgs...)
		return err
	}
	return &sent
}

func TestRunReportsToMQTT(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fwcheck.yaml")
	spec := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n" +
		"  - { from: Home, to: IoT, allow: false }\n"
	if err := os.WriteFile(file, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	original := newSystem
	t.Cleanup(func() { newSystem = original })
	newSystem = func(string) (testrun.System, error) { return fakeNetworks{}, nil }
	stateDir := filepath.Join(t.TempDir(), "state")
	originalDir := reportStateDir
	t.Cleanup(func() { reportStateDir = originalDir })
	reportStateDir = stateDir
	vars := map[string]string{"FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_USERNAME": "fwcheck"}

	// a run by hand: nothing is sent, and it says so
	sent := fakePublish(t, nil)
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"run", file}, env(vars), console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &stderr}, time.Now)
	if err == nil || strings.Contains(err.Error(), "MQTT") {
		t.Fatalf("err = %v, want only the failed test", err)
	}
	if len(*sent) != 0 || !strings.Contains(stderr.String(), "not reported to Home Assistant: only runs with FWCHECK_MQTT_REPORT=on report") {
		t.Fatalf("sent %d messages; stderr %q", len(*sent), stderr.String())
	}

	// the timer: FWCHECK_MQTT_REPORT=on
	vars["FWCHECK_MQTT_REPORT"] = "on"
	err = run(context.Background(), []string{"run", file}, env(vars), console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}, time.Now)
	if err == nil || !strings.Contains(err.Error(), "1 test(s) failed") {
		t.Fatalf("err = %v, want the failed test", err)
	}
	if len(*sent) != 12 {
		t.Fatalf("sent %d messages, want the discovery of 7 entities and the state, and discovery and state per network", len(*sent))
	}
	state := string((*sent)[7].Payload)
	if (*sent)[7].Topic != "fwcheck/state" || !strings.Contains(state, `"status":"failed"`) ||
		!strings.Contains(state, `"failures":["Home → IoT tcp/443: expected block, got connected (line 7)"]`) {
		t.Errorf("state %s", state)
	}
	home := (*sent)[9]
	if (*sent)[8].Topic != "homeassistant/sensor/fwcheck/network_vlan10/config" || home.Topic != "fwcheck/network_vlan10" ||
		string(home.Payload) != `{"network":"Home","vlan":10,"zone":"Internal","status":"failed","passed":0,"failed":1,"skipped":0,"recovered":0,`+
			`"rows":[{"to":"IoT","ip":4,"expect":"block","status":"FAIL","ports":["tcp/443"],"reason":"expected block, got connected","line":7}]}` {
		t.Errorf("Home: %s %s", home.Topic, home.Payload)
	}
	if iot := (*sent)[11]; iot.Topic != "fwcheck/network_vlan30" || !strings.Contains(string(iot.Payload), `"status":"skipped","passed":0,"failed":0,"skipped":0,"recovered":0,"rows":[]`) {
		t.Errorf("IoT: %s %s", iot.Topic, iot.Payload)
	}
	if vlans, err := readReported(stateDir); err != nil || !slices.Equal(vlans, []int{10, 30}) {
		t.Errorf("remembered %v %v", vlans, err)
	}

	// IoT leaves the file: its entity is removed
	homeOnly := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\nexpect:\n  - { from: Home, to: internet, allow: true }\n"
	if err := os.WriteFile(file, []byte(homeOnly), 0o600); err != nil {
		t.Fatal(err)
	}
	sent = fakePublish(t, nil)
	_ = run(context.Background(), []string{"run", file}, env(vars), console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}, time.Now)
	var removed []string
	for _, m := range *sent {
		if len(m.Payload) == 0 && m.Retain {
			removed = append(removed, m.Topic)
		}
	}
	if want := []string{"homeassistant/sensor/fwcheck/network_vlan30/config", "fwcheck/network_vlan30"}; !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	if vlans, err := readReported(stateDir); err != nil || !slices.Equal(vlans, []int{10}) {
		t.Errorf("remembered %v %v", vlans, err)
	}

	// a unit without StateDirectory: the report arrives, the run only warns
	reportStateDir = filepath.Join(stateDir, "mqtt-networks.json", "below-a-file")
	sent = fakePublish(t, nil)
	stderr.Reset()
	err = run(context.Background(), []string{"run", file}, env(vars), console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &stderr}, time.Now)
	if err != nil || len(*sent) == 0 || !strings.Contains(stderr.String(), "warning: remember the reported networks") ||
		!strings.Contains(stderr.String(), "warning: open ") {
		t.Errorf("err = %v, sent %d; stderr %q", err, len(*sent), stderr.String())
	}

	if err := os.WriteFile(file, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	fakePublish(t, errors.New("connect to ha:1883: refused"))
	err = run(context.Background(), []string{"run", file}, env(vars), console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}, time.Now)
	if err == nil || !strings.Contains(err.Error(), "run: report to MQTT: connect to ha:1883: refused") || !strings.Contains(err.Error(), "1 test(s) failed") {
		t.Errorf("err = %v, want both the failed test and the report", err)
	}
}

// configRun runs fwcheck config with a configuration file in a temporary directory.
func configRun(t *testing.T, path, input string, interactive bool, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errBuf bytes.Buffer
	echoes := 0
	con := console{
		In: strings.NewReader(input), Interactive: interactive, Out: &out, Err: &errBuf,
		Echo: func(bool) error { echoes++; return nil },
	}
	err = run(context.Background(), append([]string{"config"}, args...), env(map[string]string{"FWCHECK_CONFIG": path}), con, time.Now)
	return out.String(), errBuf.String(), err
}

func TestConfigSetShowUnset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fwcheck.env")
	if _, _, err := configRun(t, path, "", false, "set", "FWCHECK_INTERNET_HOST", "example.org"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := configRun(t, path, "", false, "set", "FWCHECK_MQTT_PASSWORD", "secret"); err != nil {
		t.Fatal(err)
	}
	out, _, err := configRun(t, path, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "FWCHECK_INTERNET_HOST           example.org") || strings.Contains(out, "secret") ||
		!strings.Contains(out, "FWCHECK_MQTT_PASSWORD           (set)") || !strings.Contains(out, "FWCHECK_UNIFI_URL               –") {
		t.Errorf("show:\n%s", out)
	}
	if !strings.Contains(out, "FWCHECK_MQTT_REPORT             – (the systemd unit sets it)") || strings.Contains(out, " file\n") {
		t.Errorf("show:\n%s", out)
	}

	// a value from the environment is marked, a long fingerprint shortened
	pin := strings.Repeat("AB", 32)
	if _, _, err := configRun(t, path, "", false, "set", pinVar, pin); err != nil {
		t.Fatal(err)
	}
	var shown bytes.Buffer
	vars := map[string]string{"FWCHECK_CONFIG": path, "FWCHECK_INTERNET_HOST": "example.com"}
	if err := run(context.Background(), []string{"config"}, env(vars), console{In: strings.NewReader(""), Out: &shown, Err: &bytes.Buffer{}}, time.Now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown.String(), "FWCHECK_INTERNET_HOST           example.com (environment)") ||
		!strings.Contains(shown.String(), "FWCHECK_UNIFI_CERT_FINGERPRINT  ABABABAB…ABABABAB\n") {
		t.Errorf("show:\n%s", shown.String())
	}

	if _, _, err := configRun(t, path, "", false, "unset", "FWCHECK_INTERNET_HOST"); err != nil {
		t.Fatal(err)
	}
	values, err := configfile.Read(path)
	if err != nil || values["FWCHECK_INTERNET_HOST"] != "" || values["FWCHECK_MQTT_PASSWORD"] != "secret" {
		t.Errorf("file = %v, %v", values, err)
	}

	for _, tt := range []struct {
		args    []string
		wantErr string
	}{
		{[]string{"set", "PATH", "/bin"}, "PATH is not a setting of fwcheck"},
		{[]string{"set", "FWCHECK_RUN_TIMEOUT", "soon"}, `FWCHECK_RUN_TIMEOUT "soon" is not a positive duration`},
		{[]string{"nonsense"}, `unknown config command "nonsense"`},
		{[]string{"mqtt"}, "needs a terminal"},
	} {
		if _, _, err := configRun(t, path, "", false, tt.args...); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%v: err = %v, want %q", tt.args, err, tt.wantErr)
		}
	}
}

func TestConfigMQTT(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fwcheck.env")
	sent := fakePublish(t, nil)

	_, stderr, err := configRun(t, path, "mqtt://ha\nfwcheck\nsecret\n", true, "mqtt")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if len(*sent) != 7 || !strings.HasSuffix((*sent)[0].Topic, "/config") || !strings.HasSuffix((*sent)[6].Topic, "/config") ||
		!strings.Contains(stderr, "Testing the connection to ha:1883 … ok") || !strings.Contains(stderr, "shows the device fwcheck") {
		t.Errorf("want the discovery messages and no state: %v\n%s", *sent, stderr)
	}
	values, err := configfile.Read(path)
	if err != nil || values["FWCHECK_MQTT_URL"] != "mqtt://ha" || values["FWCHECK_MQTT_USERNAME"] != "fwcheck" || values["FWCHECK_MQTT_PASSWORD"] != "secret" {
		t.Errorf("file = %v, %v", values, err)
	}

	// Enter keeps every current value, the password included
	if _, stderr, err = configRun(t, path, "\n\n\n", true, "mqtt"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "Password [keep the current one]: ") || strings.Contains(stderr, "secret") {
		t.Errorf("the password must never be shown:\n%s", stderr)
	}
	if values, _ := configfile.Read(path); values["FWCHECK_MQTT_PASSWORD"] != "secret" {
		t.Errorf("password = %q, want it kept", values["FWCHECK_MQTT_PASSWORD"])
	}

	// a broker that refuses: nothing is saved
	fakePublish(t, errors.New("broker refused the connection: not authorized"))
	_, _, err = configRun(t, path, "mqtt://ha\nfwcheck\nwrong\n", true, "mqtt")
	if err == nil || !strings.Contains(err.Error(), "not authorized; nothing was saved") {
		t.Errorf("err = %v", err)
	}
	if values, _ := configfile.Read(path); values["FWCHECK_MQTT_PASSWORD"] != "secret" {
		t.Error("a failed test must not change the file")
	}
	if _, _, err := configRun(t, path, "", true, "mqtt"); err == nil || !strings.Contains(err.Error(), "no answer, nothing was saved") {
		t.Errorf("no answer: err = %v", err)
	}
}

func TestConfigUniFi(t *testing.T) {
	url, fingerprint := newConsole(t)
	path := filepath.Join(t.TempDir(), "fwcheck.env")

	_, stderr, err := configRun(t, path, url+"\nkey\n\ny\n", true, "unifi")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "Trust this certificate and continue?") || !strings.Contains(stderr, "Testing the API key … ok (UniFi Network 10.1.85)") {
		t.Errorf("stderr:\n%s", stderr)
	}
	values, err := configfile.Read(path)
	if err != nil || values["FWCHECK_UNIFI_URL"] != url || values["FWCHECK_UNIFI_API_KEY"] != "key" ||
		values["FWCHECK_UNIFI_CERT_FINGERPRINT"] != fingerprint || values["FWCHECK_UNIFI_SITE"] != "" {
		t.Errorf("file = %v, %v; want URL, key and the confirmed fingerprint", values, err)
	}

	// with the fingerprint saved, nobody is asked again
	if _, stderr, err = configRun(t, path, "\n\nother-site\n", true, "unifi"); err == nil || !strings.Contains(err.Error(), `site "other-site" not found`) {
		t.Errorf("err = %v\n%s", err, stderr)
	}
	if strings.Contains(stderr, "Trust this certificate") {
		t.Error("a pinned certificate must not be asked for again")
	}
}

func TestConfigInternet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fwcheck.env")
	var dialed []string
	var dialErr error
	original := dialInternet
	t.Cleanup(func() { dialInternet = original })
	dialInternet = func(_ context.Context, addr string) error {
		dialed = append(dialed, addr)
		return dialErr
	}

	// Enter takes the suggestion
	_, stderr, err := configRun(t, path, "\n", true, "internet")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "Host for tests to the internet, or off [fwcheck.larmic.de]: ") || !slices.Equal(dialed, []string{"fwcheck.larmic.de:443"}) {
		t.Errorf("dialed %v\n%s", dialed, stderr)
	}
	if values, _ := configfile.Read(path); values["FWCHECK_INTERNET_HOST"] != "fwcheck.larmic.de" {
		t.Errorf("file = %v", values)
	}

	// a host that cannot be reached is not saved
	dialErr = errors.New("dial tcp: i/o timeout")
	if _, _, err := configRun(t, path, "example.org\n", true, "internet"); err == nil || !strings.Contains(err.Error(), "i/o timeout; nothing was saved") {
		t.Errorf("err = %v", err)
	}
	if _, _, err := configRun(t, path, "https://example.org\n", true, "internet"); err == nil || !strings.Contains(err.Error(), "is not a host name") {
		t.Errorf("err = %v", err)
	}
	if values, _ := configfile.Read(path); values["FWCHECK_INTERNET_HOST"] != "fwcheck.larmic.de" {
		t.Errorf("file = %v, want it unchanged", values)
	}

	// off removes it
	if _, _, err := configRun(t, path, "off\n", true, "internet"); err != nil {
		t.Fatal(err)
	}
	if values, _ := configfile.Read(path); values["FWCHECK_INTERNET_HOST"] != "" {
		t.Errorf("file = %v, want no host", values)
	}
}

func TestLoadRunConfigInternet(t *testing.T) {
	tests := []struct {
		vars    map[string]string
		host    string
		all     bool
		wantErr string
	}{
		{vars: nil},
		{vars: map[string]string{"FWCHECK_INTERNET_HOST": "off"}},
		{vars: map[string]string{"FWCHECK_INTERNET_HOST": "example.org"}, host: "example.org"},
		{vars: map[string]string{"FWCHECK_INTERNET_HOST": "example.org", "FWCHECK_INTERNET_PORTS": "web"}, host: "example.org"},
		{vars: map[string]string{"FWCHECK_INTERNET_HOST": "example.org", "FWCHECK_INTERNET_PORTS": "all"}, host: "example.org", all: true},
		{vars: map[string]string{"FWCHECK_INTERNET_PORTS": "443"}, wantErr: `FWCHECK_INTERNET_PORTS "443" is neither web nor all`},
	}
	for _, tt := range tests {
		cfg, err := loadRunConfig(env(tt.vars))
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%v: err = %v, want %q", tt.vars, err, tt.wantErr)
			}
			continue
		}
		if err != nil || cfg.InternetHost != tt.host || cfg.InternetAll != tt.all {
			t.Errorf("%v: host %q all %v err %v, want %q %v", tt.vars, cfg.InternetHost, cfg.InternetAll, err, tt.host, tt.all)
		}
	}
}
