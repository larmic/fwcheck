package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/larmic/fwcheck/internal/configfile"
	"github.com/larmic/fwcheck/internal/mqtt"
	"github.com/larmic/fwcheck/internal/report"
	"github.com/larmic/fwcheck/internal/unifi"
)

// variable is a setting of fwcheck. Secret ones are never shown.
type variable struct {
	name   string
	secret bool
}

// variables are the settings the configuration file can hold, in the order config show lists them.
var variables = []variable{
	{"FWCHECK_UNIFI_URL", false},
	{"FWCHECK_UNIFI_API_KEY", true},
	{pinVar, false},
	{"FWCHECK_UNIFI_SITE", false},
	{"FWCHECK_UNIFI_TIMEOUT", false},
	{"FWCHECK_EXPORT_DIR", false},
	{"FWCHECK_NETNS_PREFIX", false},
	{"FWCHECK_INTERNET_HOST", false},
	{"FWCHECK_RUN_TIMEOUT", false},
	{"FWCHECK_RUN_PARALLEL", false},
	{"FWCHECK_MQTT_URL", false},
	{"FWCHECK_MQTT_USERNAME", false},
	{"FWCHECK_MQTT_PASSWORD", true},
	{"FWCHECK_MQTT_TOPIC", false},
}

// runConfigCmd shows or changes the configuration file: show (the default), mqtt and unifi ask
// for their settings and test them before saving, set and unset change one value.
func runConfigCmd(ctx context.Context, args []string, getenv func(string) string, con console) error {
	path := envOr(getenv, "FWCHECK_CONFIG", configfile.DefaultPath)
	// the person who called sudo may read the file without sudo; see configfile.Update
	gid := -1
	if n, err := strconv.Atoi(getenv("SUDO_GID")); err == nil && n > 0 {
		gid = n
	}
	sub := "show"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch {
	case sub == "show" && len(args) == 0:
		return configShow(path, getenv, con)
	case sub == "mqtt" && len(args) == 0:
		return configMQTT(ctx, path, gid, con)
	case sub == "unifi" && len(args) == 0:
		return configUniFi(ctx, path, gid, con)
	case sub == "set" && len(args) == 2:
		return configSet(path, gid, args[0], args[1], con)
	case sub == "unset" && len(args) == 1:
		return configSet(path, gid, args[0], "", con)
	}
	cmd, _ := findCommand("config")
	return usageError(con.Err, cmd.usage(), fmt.Sprintf("unknown config command %q", strings.Join(append([]string{sub}, args...), " ")))
}

func configShow(path string, getenv func(string) string, con console) error {
	file, err := configfile.Read(path)
	if err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Configuration file: %s\n\n", path)
	for _, v := range variables {
		value, source := getenv(v.name), "environment"
		if value == "" || value == file[v.name] {
			value, source = file[v.name], "file"
		}
		if value == "" {
			value, source = "–", ""
		}
		if v.secret && source != "" {
			value = "(set)"
		}
		fmt.Fprintf(&b, "  %-31s %-42s %s\n", v.name, value, source)
	}
	b.WriteString("\nThe environment wins over the file. Change the file with fwcheck config mqtt, unifi, set or unset.\n")
	_, err = io.WriteString(con.Out, b.String())
	return err
}

// configSet sets one value, or removes it when value is empty.
func configSet(path string, gid int, name, value string, con console) error {
	i := slices.IndexFunc(variables, func(v variable) bool { return v.name == name })
	if i < 0 {
		return fmt.Errorf("config: %s is not a setting of fwcheck, see fwcheck config show", name)
	}
	current, err := configfile.Read(path)
	if err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	if value != "" {
		merged := func(k string) string {
			if k == name {
				return value
			}
			return current[k]
		}
		if _, err := loadRunConfig(merged); err != nil && strings.Contains(err.Error(), name) {
			return fmt.Errorf("config: %w", err)
		}
		err = configfile.Update(path, map[string]string{name: value}, nil, gid)
	} else {
		err = configfile.Update(path, nil, []string{name}, gid)
	}
	if err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	what := "set"
	if value == "" {
		what = "removed"
	}
	_, err = fmt.Fprintf(con.Err, "%s %s in %s\n", what, name, path)
	return err
}

// prompter asks for settings, one line each, showing the current value as the default.
type prompter struct {
	con console
	in  *bufio.Reader
}

func newPrompter(con console) (*prompter, console, error) {
	if !con.Interactive {
		return nil, con, errors.New("config: this asks questions and needs a terminal; set single values with fwcheck config set")
	}
	in := bufio.NewReader(con.In)
	con.In = in // the certificate question of unifi reads from the same buffer
	return &prompter{con: con, in: in}, con, nil
}

// ask asks for one value; an empty answer keeps current. A secret is typed without echo, if the
// terminal allows it, and its current value is never shown.
func (p *prompter) ask(question, current string, secret bool) (string, error) {
	shown := current
	if secret && current != "" {
		shown = "keep the current one"
	}
	prompt := question
	if shown != "" {
		prompt += " [" + shown + "]"
	}
	if _, err := fmt.Fprint(p.con.Err, prompt+": "); err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	if secret && p.con.Echo != nil {
		if err := p.con.Echo(false); err == nil {
			defer func() {
				_ = p.con.Echo(true) // best effort: the terminal shows typing again
				_, _ = fmt.Fprintln(p.con.Err)
			}()
		}
	}
	line, err := p.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("config: read answer: %w", err)
	}
	if errors.Is(err, io.EOF) && line == "" {
		return "", errors.New("config: no answer, nothing was saved")
	}
	if answer := strings.TrimSpace(line); answer != "" {
		return answer, nil
	}
	return current, nil
}

// configMQTT asks for the broker, tests the connection and saves the settings.
func configMQTT(ctx context.Context, path string, gid int, con console) error {
	current, err := configfile.Read(path)
	if err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	p, con, err := newPrompter(con)
	if err != nil {
		return err
	}
	set := map[string]string{}
	questions := []struct {
		name, question string
		secret         bool
	}{
		{"FWCHECK_MQTT_URL", "MQTT broker, e.g. mqtt://homeassistant.local:1883", false},
		{"FWCHECK_MQTT_USERNAME", "User name (empty for none)", false},
		{"FWCHECK_MQTT_PASSWORD", "Password", true},
	}
	for _, q := range questions {
		if q.name == "FWCHECK_MQTT_PASSWORD" && set["FWCHECK_MQTT_USERNAME"] == "" {
			continue
		}
		if set[q.name], err = p.ask(q.question, current[q.name], q.secret); err != nil {
			return err
		}
	}
	cfg, err := parseMQTT(set["FWCHECK_MQTT_URL"], func(k string) string {
		if v, ok := set[k]; ok {
			return v
		}
		return current[k]
	})
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	if _, err := fmt.Fprintf(con.Err, "Testing the connection to %s … ", cfg.Addr); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	opts := mqtt.Options{Addr: cfg.Addr, Username: cfg.Username, Password: cfg.Password, ClientID: "fwcheck-" + report.NodeID(cfg.Topic), Timeout: 10 * time.Second}
	if cfg.TLS {
		host, _, _ := net.SplitHostPort(cfg.Addr)
		opts.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	if err := publish(ctx, opts, nil); err != nil {
		_, _ = fmt.Fprintln(con.Err, "failed")
		return fmt.Errorf("config: %w; nothing was saved", err)
	}
	if _, err := fmt.Fprintln(con.Err, "ok"); err != nil {
		return fmt.Errorf("config: %w", err)
	}

	var unset []string
	for _, name := range []string{"FWCHECK_MQTT_USERNAME", "FWCHECK_MQTT_PASSWORD"} {
		if set[name] == "" {
			delete(set, name)
			unset = append(unset, name)
		}
	}
	return save(path, gid, set, unset, con, "Every fwcheck run now reports to Home Assistant; its device fwcheck appears after the next run.")
}

// configUniFi asks for the console, checks its certificate and the API key, and saves them.
func configUniFi(ctx context.Context, path string, gid int, con console) error {
	current, err := configfile.Read(path)
	if err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	p, con, err := newPrompter(con)
	if err != nil {
		return err
	}
	set := map[string]string{}
	if set["FWCHECK_UNIFI_URL"], err = p.ask("UniFi console, e.g. https://192.168.1.1", current["FWCHECK_UNIFI_URL"], false); err != nil {
		return err
	}
	if set["FWCHECK_UNIFI_API_KEY"], err = p.ask("API key of a view-only user", current["FWCHECK_UNIFI_API_KEY"], true); err != nil {
		return err
	}
	site := cmp.Or(current["FWCHECK_UNIFI_SITE"], "default")
	if set["FWCHECK_UNIFI_SITE"], err = p.ask("Site", site, false); err != nil {
		return err
	}
	cfg, err := loadExportConfig(func(k string) string {
		if v, ok := set[k]; ok {
			return v
		}
		return current[k]
	})
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	tlsConfig, confirmed, err := trust(ctx, cfg, con)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if confirmed != nil {
		set[pinVar] = pinValue(confirmed)
	}
	if _, err := fmt.Fprintf(con.Err, "Testing the API key … "); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	client := unifi.New(unifi.NewHTTPClient(cfg.Timeout, tlsConfig), cfg.ConsoleURL, cfg.APIKey)
	info, err := client.Info(ctx)
	if err == nil {
		_, err = client.FindSite(ctx, cfg.Site)
	}
	if err != nil {
		_, _ = fmt.Fprintln(con.Err, "failed")
		return fmt.Errorf("config: %w; nothing was saved", err)
	}
	if _, err := fmt.Fprintf(con.Err, "ok (UniFi Network %s)\n", info.ApplicationVersion); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	var unset []string
	if set["FWCHECK_UNIFI_SITE"] == "default" {
		delete(set, "FWCHECK_UNIFI_SITE")
		unset = append(unset, "FWCHECK_UNIFI_SITE")
	}
	return save(path, gid, set, unset, con, "fwcheck export now works without further settings.")
}

func save(path string, gid int, set map[string]string, unset []string, con console, next string) error {
	if err := configfile.Update(path, set, unset, gid); err != nil {
		return fmt.Errorf("config: %w (run it with sudo)", err)
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	_, err := fmt.Fprintf(con.Err, "Saved %s in %s.\n%s\n", strings.Join(names, ", "), path, next)
	return err
}
