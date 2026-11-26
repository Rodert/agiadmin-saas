// Package migrations applies the versioned MySQL schema embedded in the binary.
package migrations

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed *.up.sql
var files embed.FS

// Ready compares the database with the last zero-padded migration in this binary.
func Ready(ctx context.Context, db *sql.DB) error {
	entries, err := files.ReadDir(".")
	if err != nil {
		return err
	}
	prefix, _, _ := strings.Cut(entries[len(entries)-1].Name(), "_")
	expected, err := strconv.Atoi(prefix)
	if err != nil {
		return err
	}
	var version int
	var dirty bool
	if err := db.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations").Scan(&version, &dirty); err != nil {
		return err
	}
	if dirty || version != expected {
		return fmt.Errorf("schema version %d, dirty %t, expected %d", version, dirty, expected)
	}
	return nil
}

// Up takes ownership of db. The migration driver uses a MySQL advisory lock.
func Up(db *sql.DB) error {
	source, err := iofs.New(files, ".")
	if err != nil {
		db.Close()
		return err
	}
	driver, err := mysql.WithInstance(db, &mysql.Config{})
	if err != nil {
		db.Close()
		return err
	}
	runner, err := migrate.NewWithInstance("embedded", source, "mysql", driver)
	if err != nil {
		driver.Close()
		return err
	}
	defer runner.Close()
	if err := runner.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
