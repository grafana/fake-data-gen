package sqlfeed

import (
	"database/sql"
	"net"
	"net/url"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"    // registers "pgx"
	_ "github.com/microsoft/go-mssqldb"   // registers "sqlserver"
	_ "github.com/vertica/vertica-sql-go" // registers "vertica"
)

// DSN builds the connection string for d. port may be empty to use the dialect default.
func DSN(d Dialect, c Creds, host, port string) string {
	if port == "" {
		port = d.DefaultPort
	}
	addr := net.JoinHostPort(host, port)
	switch d.Name {
	case "mysql":
		cfg := mysqldrv.NewConfig()
		cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName = c.User, c.Pwd, "tcp", addr, c.DB
		cfg.ParseTime, cfg.Loc = true, time.UTC
		return cfg.FormatDSN()
	case "postgres":
		u := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, c.Pwd), Host: addr, Path: "/" + c.DB}
		u.RawQuery = "sslmode=disable"
		return u.String()
	case "vertica":
		u := url.URL{Scheme: "vertica", User: url.UserPassword(c.User, c.Pwd), Host: addr, Path: "/" + c.DB}
		u.RawQuery = "tlsmode=none"
		return u.String()
	default: // mssql
		u := url.URL{Scheme: "sqlserver", User: url.UserPassword(c.User, c.Pwd), Host: addr}
		u.RawQuery = url.Values{"database": {c.DB}, "encrypt": {"disable"}}.Encode()
		return u.String()
	}
}

// Open opens a pool (max 5 connections, like the Sequelize config). It does not connect; Feed.Setup does.
func Open(d Dialect, c Creds, host, port string) (*sql.DB, error) {
	db, err := sql.Open(d.Driver, DSN(d, c, host, port))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(5)
	db.SetConnMaxIdleTime(10 * time.Second)
	return db, nil
}
