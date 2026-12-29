// Package dataset loads the recorded series embedded from data/*.json.
package dataset

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// Point is one recorded sample. Value is nil for gaps (JSON null).
type Point struct {
	Value *float64
	Ts    int64 // unix seconds
}

// UnmarshalJSON decodes the [value|null, timestamp] pair form.
func (p *Point) UnmarshalJSON(b []byte) error {
	var raw [2]*float64
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("datapoint %s: %w", b, err)
	}
	if raw[1] == nil {
		return fmt.Errorf("datapoint %s: missing timestamp", b)
	}
	p.Value = raw[0]
	p.Ts = int64(*raw[1])
	return nil
}

// Series is one named line of points within a File.
type Series struct {
	Target     string  `json:"target"`
	Datapoints []Point `json:"datapoints"`
}

// File is one data/*.json document.
type File struct {
	Name            string   `json:"-"`
	Pattern         string   `json:"pattern"`
	Retention       []int    `json:"retention"`
	SecondsPerPoint int      `json:"secondsPerPoint"`
	Aggregation     string   `json:"aggregation"`
	Data            []Series `json:"data"`
}

// Load reads every *.json file in dir of fsys (use data.FS with dir "."), in filename order, which is the order
// Node's readdirSync produced.
func Load(fsys fs.FS, dir string) ([]File, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		// Node used indexOf('.json') === -1 to skip, so keep that loose match.
		if !e.IsDir() && strings.Contains(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	files := make([]File, 0, len(names))
	for _, n := range names {
		b, err := fs.ReadFile(fsys, path.Join(dir, n))
		if err != nil {
			return nil, err
		}
		var f File
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		f.Name = n
		files = append(files, f)
	}
	return files, nil
}
