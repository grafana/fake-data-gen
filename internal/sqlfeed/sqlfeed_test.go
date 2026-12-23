package sqlfeed

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
)

// The SQL must be exactly what Sequelize 6 generated for the Node model.
func TestSQLMatchesSequelizeOutput(t *testing.T) {
	b, err := os.ReadFile("testdata/sequelize_sql.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]struct{ Drop, Create, Insert string }
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]Dialect{"mysql": MySQL, "postgres": Postgres, "mssql": MSSQL} {
		g := golden[name]
		if d.Drop != g.Drop || d.Create != g.Create || d.Insert != g.Insert {
			t.Errorf("%s differs from Sequelize\n drop   %q vs %q\n create %q vs %q\n insert %q vs %q", name, d.Drop, g.Drop, d.Create, g.Create, d.Insert, g.Insert)
		}
	}
}

func TestBindInsert(t *testing.T) {
	if got := MySQL.BindInsert(); !strings.HasSuffix(got, "VALUES (?,?,?,?,?,?);") {
		t.Errorf("mysql: %s", got)
	}
	if got := Postgres.BindInsert(); !strings.HasSuffix(got, "VALUES ($1,$2,$3,$4,$5,$6);") {
		t.Errorf("postgres: %s", got)
	}
	if got := MSSQL.BindInsert(); !strings.HasSuffix(got, "VALUES (@p1,@p2,@p3,@p4,@p5,@p6);") {
		t.Errorf("mssql: %s", got)
	}
}

func TestDSN(t *testing.T) {
	c := Creds{DB: "grafana", User: "grafana", Pwd: "Password!"}
	tests := []struct {
		d    Dialect
		port string
		want string
	}{
		{MySQL, "", "grafana:Password!@tcp(db:3306)/grafana?"},
		{Postgres, "5433", "postgres://grafana:Password%21@db:5433/grafana?sslmode=disable"},
		{MSSQL, "", "sqlserver://grafana:Password%21@db:1433?database=grafana&encrypt=disable"},
	}
	for _, tt := range tests {
		got := DSN(tt.d, c, "db", tt.port)
		if !strings.HasPrefix(got, tt.want) {
			t.Errorf("%s: got %q, want prefix %q", tt.d.Name, got, tt.want)
		}
	}
	if got := DSN(MySQL, c, "db", ""); !strings.Contains(got, "parseTime=true") {
		t.Errorf("mysql dsn must parse times (the driver default location is UTC): %s", got)
	}
}

func TestRows(t *testing.T) {
	f := NewFeed(nil, Postgres, rand.New(rand.NewPCG(1, 2)))
	f.Clock = &clock.Fixed{T: time.Date(2026, 12, 23, 13, 37, 21, 0, time.FixedZone("x", 3600))}
	rows := f.Rows()
	if len(rows) != 19 {
		t.Fatalf("len = %d", len(rows))
	}
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Measurement]++
		if r.CreatedAt.Location() != time.UTC {
			t.Fatalf("createdAt must be UTC")
		}
	}
	want := map[string]int{"logins.count": 12, "cpu": 3, "payment.started": 2, "payment.ended": 2}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("%s: %d rows, want %d", k, counts[k], v)
		}
	}
	if rows[5].Hostname != "asd/ space/ metric" || rows[6].Hostname != `asd2\ asd\1` || rows[8].Hostname != `server\5` {
		t.Errorf("awkward hostnames not preserved: %q %q %q", rows[5].Hostname, rows[6].Hostname, rows[8].Hostname)
	}
	// 12 logins.count rows share one walk: consecutive differences within +-1 and it starts near 100
	prev := 100.0
	for i := 0; i < 12; i++ {
		if d := rows[i].Value - prev; d < -1 || d >= 1 {
			t.Fatalf("row %d step %v", i, d)
		}
		prev = rows[i].Value
	}
}

// --- a recording database/sql driver ---

type recorder struct {
	mu      sync.Mutex
	execs   []execRec
	failing bool
}
type execRec struct {
	query string
	args  []driver.Value
}

func (r *recorder) Open(string) (driver.Conn, error) { return &recConn{r}, nil }

type recConn struct{ r *recorder }

func (c *recConn) Prepare(q string) (driver.Stmt, error) { return &recStmt{c.r, q}, nil }
func (c *recConn) Close() error                          { return nil }
func (c *recConn) Begin() (driver.Tx, error)             { return nil, driver.ErrSkip }

type recStmt struct {
	r *recorder
	q string
}

func (s *recStmt) Close() error  { return nil }
func (s *recStmt) NumInput() int { return -1 }
func (s *recStmt) Exec(args []driver.Value) (driver.Result, error) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	s.r.execs = append(s.r.execs, execRec{s.q, args})
	return driver.RowsAffected(1), nil
}
func (s *recStmt) Query([]driver.Value) (driver.Rows, error) { return nil, driver.ErrSkip }

var drvSeq int

func newRecordingDB(t *testing.T) (*sql.DB, *recorder) {
	t.Helper()
	rec := &recorder{}
	drvSeq++
	name := "recorder" + string(rune('a'+drvSeq))
	sql.Register(name, rec)
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, rec
}

func TestRunDropsCreatesThenInserts(t *testing.T) {
	db, rec := newRecordingDB(t)
	f := NewFeed(db, MySQL, rand.New(rand.NewPCG(1, 2)))
	f.Interval = 15 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	_ = f.Run(ctx)

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.execs) < 2+1+19 {
		t.Fatalf("only %d statements", len(rec.execs))
	}
	if rec.execs[0].query != MySQL.Drop || rec.execs[1].query != MySQL.Create {
		t.Fatalf("setup order: %q then %q", rec.execs[0].query, rec.execs[1].query)
	}
	// every tick re-creates the table if needed, then 19 inserts
	if rec.execs[2].query != MySQL.Create {
		t.Fatalf("expected CREATE IF NOT EXISTS before inserts, got %q", rec.execs[2].query)
	}
	ins := rec.execs[3]
	if ins.query != MySQL.BindInsert() || len(ins.args) != 6 {
		t.Fatalf("insert = %+v", ins)
	}
	if _, ok := ins.args[0].(time.Time); !ok {
		t.Errorf("first arg must be the createdAt time, got %T", ins.args[0])
	}
	if ins.args[4] != "logins.count" {
		t.Errorf("measurement arg = %v", ins.args[4])
	}
}

func TestVerticaDialect(t *testing.T) {
	if got := Vertica.BindInsert(); !strings.HasSuffix(got, "VALUES (?,?,?,?,?,?);") && !strings.HasSuffix(got, "VALUES (?,?,?,?,?,?)") {
		t.Errorf("vertica binds with ?: %s", got)
	}
	r := Row{CreatedAt: time.Unix(1, 0), Source: "s", Hostname: "h", Datacenter: "d", Measurement: "m", Value: 2}
	args := Vertica.args(r)
	if args[0] != "m" || args[4] != r.CreatedAt || args[5] != 2.0 {
		t.Errorf("vertica column order is measurement, source, hostname, datacenter, createdAt, value: %v", args)
	}
	if got := MySQL.args(r); got[0] != r.CreatedAt || got[4] != "m" {
		t.Errorf("sequelize order is createdAt first: %v", got)
	}
	if Vertica.RecreateEachTick || !Postgres.RecreateEachTick {
		t.Error("only the sequelize dialects re-create the table on every tick")
	}
	if !strings.Contains(Vertica.Create, "VARCHAR(64)") || strings.Contains(Vertica.Create, "id") {
		t.Errorf("vertica table has no id column: %s", Vertica.Create)
	}
	if !strings.HasPrefix(DSN(Vertica, Creds{DB: "docker", User: "dbadmin", Pwd: "dbadmin"}, "v", ""), "vertica://dbadmin:dbadmin@v:5433/docker?") {
		t.Error("vertica dsn")
	}
}

func TestRunWithoutRecreateForVertica(t *testing.T) {
	db, rec := newRecordingDB(t)
	f := NewFeed(db, Vertica, rand.New(rand.NewPCG(1, 2)))
	f.Interval = 15 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	_ = f.Run(ctx)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.execs[0].query != Vertica.Drop || rec.execs[1].query != Vertica.Create || rec.execs[2].query == Vertica.Create {
		t.Fatalf("expected drop, create, then straight to inserts: %q %q %q", rec.execs[0].query, rec.execs[1].query, rec.execs[2].query)
	}
}

// Every dialect must name a driver that is actually linked in; a missing blank import only fails at run time otherwise.
func TestEveryDialectDriverIsRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, n := range sql.Drivers() {
		registered[n] = true
	}
	for _, d := range []Dialect{MySQL, Postgres, MSSQL, Vertica} {
		if !registered[d.Driver] {
			t.Errorf("%s: database/sql driver %q is not registered (missing blank import in open.go?)", d.Name, d.Driver)
		}
		if _, err := Open(d, Creds{DB: "x", User: "u", Pwd: "p"}, "localhost", ""); err != nil {
			t.Errorf("%s: Open: %v", d.Name, err)
		}
	}
}
