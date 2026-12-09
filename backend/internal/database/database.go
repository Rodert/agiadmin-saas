package database

import (
	"context"
	"database/sql"
	"io"
	"log"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Connect returns a bounded pool shared by all application modules.
func Connect(ctx context.Context, cfg *driver.Config) (*sql.DB, error) {
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(20)
	pool.SetMaxIdleConns(5)
	pool.SetConnMaxLifetime(5 * time.Minute)
	// 数据库可能比应用晚就绪（新老 Docker Compose 都不保证启动顺序），简单重试兜底。
	for attempt := 0; ; attempt++ {
		if err = pool.PingContext(ctx); err == nil {
			return pool, nil
		}
		if attempt >= 60 {
			pool.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func ORM(pool *sql.DB, logOutput io.Writer) (*gorm.DB, error) {
	queryLogger := logger.New(log.New(logOutput, "", log.LstdFlags), logger.Config{
		SlowThreshold: 500 * time.Millisecond, LogLevel: logger.Warn, IgnoreRecordNotFoundError: true, ParameterizedQueries: true,
	})
	return gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{Logger: queryLogger, DisableAutomaticPing: true})
}
