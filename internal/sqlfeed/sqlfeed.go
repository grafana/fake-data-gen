// Package sqlfeed ports the mysql / postgres / mssql feed (sql_data.js) onto database/sql.
//
// Sequelize is gone; the SQL below is exactly what Sequelize 6 generated for the same model (checked by a golden test
// against statements captured from the Node dependency), so tables created by this port are identical to the old ones:
// same quoting, same camelCase "createdAt" column, same types.
package sqlfeed

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/runner"
	"github.com/grafana/fake-data-gen/internal/walk"
)

// Dialect holds the per-database SQL. Insert uses canonical $1..$6 placeholders, see BindInsert.
type Dialect struct {
	Name        string
	Driver      string // database/sql driver name
	DefaultPort string
	Drop        string
	Create      string
	Insert      string
}

// The three supported databases.
var (
	MySQL = Dialect{
		Name: "mysql", Driver: "mysql", DefaultPort: "3306",
		Drop:   "DROP TABLE IF EXISTS `grafana_metric`;",
		Create: "CREATE TABLE IF NOT EXISTS `grafana_metric` (`id` INTEGER auto_increment , `createdAt` DATETIME, `source` VARCHAR(255), `hostname` VARCHAR(255), `datacenter` VARCHAR(255), `measurement` VARCHAR(255), `value` FLOAT, PRIMARY KEY (`id`)) ENGINE=InnoDB;",
		Insert: "INSERT INTO `grafana_metric` (`createdAt`,`source`,`hostname`,`datacenter`,`measurement`,`value`) VALUES ($1,$2,$3,$4,$5,$6);",
	}
	Postgres = Dialect{
		Name: "postgres", Driver: "pgx", DefaultPort: "5432",
		Drop:   `DROP TABLE IF EXISTS "grafana_metric";`,
		Create: `CREATE TABLE IF NOT EXISTS "grafana_metric" ("id"  SERIAL , "createdAt" TIMESTAMP WITH TIME ZONE, "source" VARCHAR(255), "hostname" VARCHAR(255), "datacenter" VARCHAR(255), "measurement" VARCHAR(255), "value" FLOAT, PRIMARY KEY ("id"));`,
		Insert: `INSERT INTO "grafana_metric" ("createdAt","source","hostname","datacenter","measurement","value") VALUES ($1,$2,$3,$4,$5,$6);`,
	}
	MSSQL = Dialect{
		Name: "mssql", Driver: "sqlserver", DefaultPort: "1433",
		Drop:   "IF OBJECT_ID('[grafana_metric]', 'U') IS NOT NULL DROP TABLE [grafana_metric];",
		Create: "IF OBJECT_ID('[grafana_metric]', 'U') IS NULL CREATE TABLE [grafana_metric] ([id] INTEGER IDENTITY(1,1) , [createdAt] DATETIMEOFFSET NULL, [source] NVARCHAR(255) NULL, [hostname] NVARCHAR(255) NULL, [datacenter] NVARCHAR(255) NULL, [measurement] NVARCHAR(255) NULL, [value] FLOAT NULL, PRIMARY KEY ([id]));",
		Insert: "INSERT INTO [grafana_metric] ([createdAt],[source],[hostname],[datacenter],[measurement],[value]) VALUES ($1,$2,$3,$4,$5,$6);",
	}
)

// BindInsert rewrites the canonical $n placeholders for the driver: ? for mysql, @pN for sqlserver, $N otherwise.
func (d Dialect) BindInsert() string {
	q := d.Insert
	for n := 6; n >= 1; n-- {
		var ph string
		switch d.Name {
		case "mysql":
			ph = "?"
		case "mssql":
			ph = "@p" + strconv.Itoa(n)
		default:
			continue
		}
		q = strings.ReplaceAll(q, "$"+strconv.Itoa(n), ph)
	}
	return q
}

// Creds are the fixed credentials the docker blocks use.
type Creds struct{ DB, User, Pwd string }

// Row is one inserted metric.
type Row struct {
	CreatedAt   time.Time
	Source      string
	Hostname    string
	Datacenter  string
	Measurement string
	Value       float64
}

type spec struct {
	measurement, source, hostname, datacenter string
	start, variation                          float64
}

func logins(source, host, dc string) spec { return spec{"logins.count", source, host, dc, 100, 2} }

// specs are written on every tick in this order (same list as the Node file).
var specs = []spec{
	logins("backend", "10.1.100.1", "America"),
	logins("backend", "10.1.100.10", "America"),
	logins("backend", "server1", "America"),
	logins("backend", "server2", "America"),
	logins("backend", "server3", "Europe"),
	logins("backend", "asd/ space/ metric", "Europe"),
	logins("backend", `asd2\ asd\1`, "Europe"),
	logins("backend", "server4", "Europe"),
	logins("backend", `server\5`, "Asia"),
	logins("backend", "server/7", "Africa"),
	logins("site", "server1", "America"),
	logins("site", "server2", "America"),
	{"cpu", "site", "server1", "America", 100, 2},
	{"cpu", "site", "server2", "America", 100, 2},
	{"cpu", "site", "server2", "America", 100, 2},
	{"payment.started", "frontend", "server2", "America", 1000, 5},
	{"payment.started", "frontend", "server1", "America", 1000, 5},
	{"payment.ended", "frontend", "server1", "America", 1000, 5},
	{"payment.ended", "frontend", "server1", "America", 1000, 5},
}

// Feed writes rows to a database.
type Feed struct {
	DB       *sql.DB
	Dialect  Dialect
	Clock    clock.Clock
	Interval time.Duration // 10 s in production
	walker   *walk.Walker
}

// NewFeed returns a feed on an open database.
func NewFeed(db *sql.DB, d Dialect, rng *rand.Rand) *Feed {
	return &Feed{DB: db, Dialect: d, Clock: clock.Real{}, Interval: 10 * time.Second, walker: walk.New(rng)}
}

// Rows advances the walks and returns the 19 rows of one tick. The walk state is shared per measurement name.
func (f *Feed) Rows() []Row {
	now := f.Clock.Now().UTC()
	rows := make([]Row, len(specs))
	for i, s := range specs {
		rows[i] = Row{now, s.source, s.hostname, s.datacenter, s.measurement, f.walker.Step(s.measurement, s.start, s.variation)}
	}
	return rows
}

func (f *Feed) insert(ctx context.Context, r Row) error {
	_, err := f.DB.ExecContext(ctx, f.Dialect.BindInsert(), r.CreatedAt, r.Source, r.Hostname, r.Datacenter, r.Measurement, r.Value)
	return err
}

// Setup waits for the database, then drops and re-creates the table (Metric.sync({force: true})).
func (f *Feed) Setup(ctx context.Context) error {
	for {
		err := f.DB.PingContext(ctx)
		if err == nil {
			for _, q := range []string{f.Dialect.Drop, f.Dialect.Create} {
				if _, err = f.DB.ExecContext(ctx, q); err != nil {
					break
				}
			}
		}
		if err == nil {
			return nil
		}
		log.Printf("waiting for %s: %v", f.Dialect.Name, err)
		if !runner.Sleep(ctx, 2*time.Second) {
			return ctx.Err()
		}
	}
}

// Run sets up the table and inserts every Interval until ctx is cancelled.
func (f *Feed) Run(ctx context.Context) error {
	if err := f.Setup(ctx); err != nil {
		return err
	}
	runner.Every(ctx, f.Interval, func() {
		// Node ran sequelize.sync() (CREATE TABLE IF NOT EXISTS) before every insert, which recreates a dropped table.
		if _, err := f.DB.ExecContext(ctx, f.Dialect.Create); err != nil {
			runner.LogErr(ctx, "randomWalk", err)
			return
		}
		for _, r := range f.Rows() {
			if err := f.insert(ctx, r); err != nil {
				runner.LogErr(ctx, "randomWalk", err)
			}
		}
	})
	return ctx.Err()
}

func (c Creds) String() string { return fmt.Sprintf("%s@%s", c.User, c.DB) }
