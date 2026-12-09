package config

import (
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

func Env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func Database() (*mysql.Config, error) {
	cfg := mysql.NewConfig()
	cfg.User = Env("MYSQL_USER", "agiadmin")
	cfg.Passwd = os.Getenv("MYSQL_PASSWORD")
	cfg.DBName = Env("MYSQL_DATABASE", "agiadmin")
	if cfg.DBName == "" || cfg.User == "" || cfg.Passwd == "" {
		return nil, errors.New("MYSQL_DATABASE, MYSQL_USER and MYSQL_PASSWORD are required")
	}
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(Env("MYSQL_HOST", "127.0.0.1"), Env("MYSQL_PORT", "3306"))
	cfg.ParseTime = true
	cfg.Timeout = 4 * time.Second
	cfg.ReadTimeout = 10 * time.Second
	cfg.WriteTimeout = 10 * time.Second
	cfg.Params = map[string]string{"time_zone": "'+00:00'"}
	cfg.TLSConfig = Env("MYSQL_TLS", "false")
	return cfg, nil
}

// IntegrationDatabase accepts a dedicated test schema or the explicit database
// of an isolated test environment.
func IntegrationDatabase() (*mysql.Config, error) {
	cfg, err := Database()
	if err != nil {
		return nil, err
	}
	if name := os.Getenv("MYSQL_TEST_DATABASE"); name != "" {
		cfg.DBName = name
	} else if cfg.DBName == "agiadmin" {
		return nil, errors.New("set MYSQL_TEST_DATABASE to the migrated test database")
	}
	return cfg, nil
}

type Server struct {
	Address, PlatformHost, RedisAddress, RedisPassword string
	TokenKey                                           []byte
}

func ServerConfig() (Server, error) {
	c := Server{
		Address:       Env("HTTP_ADDR", "127.0.0.1:8080"),
		PlatformHost:  strings.ToLower(strings.TrimSuffix(Env("PLATFORM_HOST", "localhost"), ".")),
		RedisAddress:  net.JoinHostPort(Env("REDIS_HOST", "127.0.0.1"), Env("REDIS_PORT", "6379")),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		TokenKey:      []byte(os.Getenv("TOKEN_SECRET")),
	}
	if len(c.TokenKey) < 32 {
		return c, errors.New("TOKEN_SECRET must contain at least 32 bytes")
	}
	return c, nil
}
