package dataset_test

import (
	"regexp"
	"testing"
	"testing/fstest"

	"github.com/grafana/fake-data-gen/data"
	"github.com/grafana/fake-data-gen/internal/dataset"
)

var targetTmpl = regexp.MustCompile(`<%=\s*target\s*%>`)

func TestEmbeddedFilesAreWellFormed(t *testing.T) {
	files, err := dataset.Load(data.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 20 {
		t.Fatalf("expected the full data set, got %d files", len(files))
	}
	for _, f := range files {
		if f.SecondsPerPoint <= 0 {
			t.Errorf("%s: secondsPerPoint = %d", f.Name, f.SecondsPerPoint)
		}
		if len(f.Retention) != 3 {
			t.Errorf("%s: retention %v must have 3 entries (<=1d, <=7d, older)", f.Name, f.Retention)
		}
		if !targetTmpl.MatchString(f.Pattern) {
			t.Errorf("%s: pattern %q has no target placeholder", f.Name, f.Pattern)
		}
		if len(f.Data) == 0 {
			t.Errorf("%s: no series", f.Name)
		}
		for _, s := range f.Data {
			if s.Target == "" || len(s.Datapoints) == 0 {
				t.Errorf("%s: series %q empty", f.Name, s.Target)
			}
			for i := 1; i < len(s.Datapoints); i++ {
				if s.Datapoints[i].Ts <= s.Datapoints[i-1].Ts {
					t.Errorf("%s/%s: timestamps not increasing at %d", f.Name, s.Target, i)
					break
				}
			}
		}
		switch f.Aggregation {
		case "avg", "sum":
		default:
			t.Errorf("%s: unknown aggregation %q", f.Name, f.Aggregation)
		}
	}
}

func TestLoadOrderAndFiltering(t *testing.T) {
	fsys := fstest.MapFS{
		"b.json":   {Data: []byte(`{"pattern":"b.<%= target %>","retention":[10,60,600],"secondsPerPoint":10,"aggregation":"sum","data":[]}`)},
		"a.json":   {Data: []byte(`{"pattern":"a.<%= target %>","retention":[10,60,600],"secondsPerPoint":10,"aggregation":"sum","data":[]}`)},
		"notes.md": {Data: []byte("ignored")},
	}
	files, err := dataset.Load(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "a.json" || files[1].Name != "b.json" {
		t.Fatalf("got %+v", files)
	}
}

func TestPointNullAndErrors(t *testing.T) {
	good := `{"pattern":"p","retention":[1,2,3],"secondsPerPoint":10,"aggregation":"sum","data":[{"target":"t","datapoints":[[null,100],[1.5,110]]}]}`
	files, err := dataset.Load(fstest.MapFS{"x.json": {Data: []byte(good)}}, ".")
	if err != nil {
		t.Fatal(err)
	}
	pts := files[0].Data[0].Datapoints
	if pts[0].Value != nil || pts[0].Ts != 100 {
		t.Errorf("null point decoded as %+v", pts[0])
	}
	if pts[1].Value == nil || *pts[1].Value != 1.5 || pts[1].Ts != 110 {
		t.Errorf("point decoded as %+v", pts[1])
	}
	for _, bad := range []string{`{"data":[{"target":"t","datapoints":[[1]]}]}`, `not json`} {
		if _, err := dataset.Load(fstest.MapFS{"x.json": {Data: []byte(bad)}}, "."); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}
