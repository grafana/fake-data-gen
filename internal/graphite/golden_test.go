package graphite_test

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/data"
	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/dataset"
	"github.com/grafana/fake-data-gen/internal/graphite"
)

// The golden files were captured from the Node implementation (with the lodash 3 _.template call restored, see
// graphite.Key) run with TZ=UTC, the clock pinned to 2026-12-23T13:37:21Z and `--import --days 1`.
// Node's `--days N` means N passes over the recording, so the golden is compared through ImportPasses (the Node
// stopping rule); Import itself stops on elapsed time (see TestImportReachesBackRequestedDays).
// The Go loop must reproduce the Node output byte for byte.
func TestImportMatchesNodeGolden(t *testing.T) {
	files, err := dataset.Load(data.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"0.9", "1.1"} {
		t.Run(version, func(t *testing.T) {
			f, err := os.Open(fmt.Sprintf("testdata/import_%s_days1.txt.gz", version))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			zr, err := gzip.NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			want := bufio.NewScanner(zr)
			want.Buffer(make([]byte, 1<<20), 1<<20)

			clk := &clock.Fixed{T: time.Date(2026, 12, 23, 13, 37, 21, 0, time.UTC)}
			n := 0
			var mismatch string
			graphite.ImportPasses(func(l graphite.Line) {
				n++
				if mismatch != "" {
					return
				}
				if !want.Scan() {
					mismatch = fmt.Sprintf("line %d: Go produced extra output %q", n, l.String())
					return
				}
				if got := l.String(); got != want.Text() {
					mismatch = fmt.Sprintf("line %d:\n  go   %q\n  node %q", n, got, want.Text())
				}
			}, files, version, 1, clk)

			if mismatch != "" {
				t.Fatal(mismatch)
			}
			if want.Scan() {
				t.Fatalf("Node produced more output than Go after %d lines, next: %q", n, strings.TrimSpace(want.Text()))
			}
			if n < 70000 {
				t.Fatalf("suspiciously few lines: %d", n)
			}
		})
	}
}
