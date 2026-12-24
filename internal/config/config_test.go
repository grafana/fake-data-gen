package config

import (
	"bytes"
	"errors"
	"flag"
	"reflect"
	"strings"
	"testing"
)

func TestParseStartShArguments(t *testing.T) {
	o, err := Parse([]string{"--graphite", "--server", "10.0.0.1", "--port", "2003", "--live", "--import", "--days", "3", "--graphite-version", "1.1"})
	if err != nil {
		t.Fatal(err)
	}
	want := Options{Graphite: true, Server: "10.0.0.1", Port: "2003", Live: true, Import: true, Days: "3", GraphiteVersion: "1.1"}
	if !reflect.DeepEqual(o, want) {
		t.Fatalf("got %+v\nwant %+v", o, want)
	}
}

func TestParseShortFlagsAndEqualsForm(t *testing.T) {
	o, err := Parse([]string{"-g", "-i", "-l", "-s", "h", "-p", "1", "-d", "2", "--port=9", "-o", "-V"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Graphite || !o.Import || !o.Live || o.Server != "h" || o.Port != "9" || o.Days != "2" || !o.OpenTSDB || !o.ShowVersion {
		t.Fatalf("%+v", o)
	}
}

func TestParseEveryDatasourceFlag(t *testing.T) {
	flags := map[string]func(Options) bool{
		"--opentsdb":       func(o Options) bool { return o.OpenTSDB },
		"--influxdb":       func(o Options) bool { return o.InfluxDB },
		"--influxdb08":     func(o Options) bool { return o.InfluxDB08 },
		"--kairosdb":       func(o Options) bool { return o.KairosDB },
		"--elasticsearch":  func(o Options) bool { return o.Elasticsearch },
		"--elasticsearch6": func(o Options) bool { return o.Elasticsearch6 },
		"--elasticsearch7": func(o Options) bool { return o.Elasticsearch7 },
		"--prom":           func(o Options) bool { return o.Prom },
		"--mysql":          func(o Options) bool { return o.MySQL },
		"--postgres":       func(o Options) bool { return o.Postgres },
		"--mssql":          func(o Options) bool { return o.MSSQL },
		"--vertica":        func(o Options) bool { return o.Vertica },
		"--newrelic":       func(o Options) bool { return o.NewRelic },
		"--grafanaLive":    func(o Options) bool { return o.GrafanaLive },
	}
	for f, get := range flags {
		o, err := Parse([]string{f})
		if err != nil || !get(o) {
			t.Errorf("%s: err=%v opts=%+v", f, err, o)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown flag":        {"--nope"},
		"stray argument":      {"--graphite", "oops"},
		"import without days": {"--graphite", "--import"},
		"bad days":            {"--graphite", "--import", "--days", "abc"},
		"missing value":       {"--server"},
	} {
		if _, err := Parse(args); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestDaysValue(t *testing.T) {
	if d, err := (Options{Days: "2.5"}).DaysValue(); err != nil || d != 2.5 {
		t.Fatalf("%v %v", d, err)
	}
	if _, err := (Options{}).DaysValue(); err == nil {
		t.Fatal("empty days must error")
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func gw(ip string, err error) func() (string, error) {
	return func() (string, error) { return ip, err }
}

func TestArgsFromEnvDefaultsEqualStartSh(t *testing.T) {
	args, err := ArgsFromEnv(env(nil), gw("172.17.0.1", nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--graphite", "--server", "172.17.0.1", "--port", "2003", "--live", "--import", "--days", "3", "--graphite-version", "0.9"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("got %v", args)
	}
	if _, err := Parse(args); err != nil {
		t.Fatalf("generated args must parse: %v", err)
	}
}

func TestArgsFromEnvOverrides(t *testing.T) {
	args, err := ArgsFromEnv(env(map[string]string{
		"FD_DATASOURCE": "elasticsearch7", "FD_PORT": "9200", "FD_SERVER": "es", "FD_GRAPHITE_VERSION": "1.1",
	}), gw("", errors.New("must not be called when FD_SERVER is set")))
	if err != nil {
		t.Fatal(err)
	}
	o, err := Parse(args)
	if err != nil || !o.Elasticsearch7 || o.Server != "es" || o.Port != "9200" || o.GraphiteVersion != "1.1" {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestArgsFromEnvNewRelicAddsCredentials(t *testing.T) {
	args, err := ArgsFromEnv(env(map[string]string{"FD_DATASOURCE": "newrelic", "FD_SERVER": "x", "FD_NR_API_KEY": "k", "FD_NR_ACCOUNT_ID": "42"}), gw("", nil))
	if err != nil {
		t.Fatal(err)
	}
	o, err := Parse(args)
	if err != nil || !o.NewRelic || o.APIKey != "k" || o.AccountID != "42" {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestArgsFromEnvGatewayFailure(t *testing.T) {
	if _, err := ArgsFromEnv(env(nil), gw("", errors.New("no route"))); err == nil {
		t.Fatal("expected error when no server and no gateway")
	}
}

func TestArgsFromEnvNoGatewayIsFineWhenServerIsUnused(t *testing.T) {
	for _, ds := range []string{"prom", "grafanaLive", "influxdb08", "newrelic"} {
		args, err := ArgsFromEnv(env(map[string]string{"FD_DATASOURCE": ds}), gw("", errors.New("no route")))
		if err != nil {
			t.Errorf("%s: %v", ds, err)
			continue
		}
		if _, err := Parse(args); err != nil {
			t.Errorf("%s: generated args must parse: %v", ds, err)
		}
	}
}

func TestRedactArgsHidesOnlyTheAPIKey(t *testing.T) {
	args, err := ArgsFromEnv(env(map[string]string{"FD_DATASOURCE": "newrelic", "FD_SERVER": "x", "FD_NR_API_KEY": "dummy-key", "FD_NR_ACCOUNT_ID": "42"}), gw("", nil))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(RedactArgs(args), " ")
	if strings.Contains(got, "dummy-key") || !strings.HasSuffix(got, "--apiKey <redacted> --accountId 42") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(strings.Join(args, " "), "dummy-key") {
		t.Fatal("RedactArgs must not modify its input")
	}
}

func TestHelp(t *testing.T) {
	for _, a := range []string{"-h", "--help"} {
		if _, err := Parse([]string{a}); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s: err = %v", a, err)
		}
	}
	var buf bytes.Buffer
	Usage(&buf)
	for _, want := range []string{"-g, --graphite ", "--graphite-version <value>", "--elasticsearch7", "-V, --version", "-h, --help"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("usage lacks %q:\n%s", want, buf.String())
		}
	}
}
