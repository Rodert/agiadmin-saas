package main

import (
	"agiadmin/backend/internal/app"
	"context"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"agiadmin/backend/internal/config"
	"agiadmin/backend/internal/database"
	"agiadmin/backend/internal/httpapi"
	"agiadmin/backend/internal/provider"
	"agiadmin/backend/internal/system"
	"agiadmin/backend/internal/tenant"
	"agiadmin/backend/internal/updater"
	"agiadmin/backend/internal/worker"
	"agiadmin/backend/migrations"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], logger); err != nil {
		logger.Error("command_failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New("usage: agiadmin migrate | serve | worker | updater | create-tenant | create-platform-admin | enable-image | seed-demo")
	}
	cmd := args[0]
	switch cmd {
	case "migrate", "serve", "worker", "updater", "create-tenant", "create-platform-admin", "enable-image", "seed-demo":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	if cmd == "updater" {
		return updater.Run(ctx, logger)
	}
	cfg, err := config.Database()
	if err != nil {
		return err
	}
	cfg.MultiStatements = cmd == "migrate"
	pool, err := database.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	if cmd == "migrate" {
		if err := migrations.Up(pool); err != nil {
			return err
		}
		logger.Info("schema_up_to_date")
		return nil
	}
	defer pool.Close()
	db, err := database.ORM(pool, os.Stderr)
	if err != nil {
		return err
	}
	if cmd == "create-platform-admin" {
		flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
		account := flags.String("account", "", "平台管理员账号")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		password := os.Getenv("PLATFORM_ADMIN_PASSWORD")
		if strings.TrimSpace(*account) == "" || len(*account) > 100 || len(password) < 8 || len(password) > 72 {
			return errors.New("provide an account and an 8–72 byte PLATFORM_ADMIN_PASSWORD")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO platform_admin (account,password_hash,must_change_password,role) VALUES (?,?,1,'owner')", *account, string(hash)).Error; err != nil {
				return err
			}
			var row struct{ ID int64 }
			if err := tx.Table("platform_admin").Select("id").Where("account=?", *account).Take(&row).Error; err != nil {
				return err
			}
			return system.BindAdminRole(ctx, tx, system.PlatformScope(), "platform_admin", row.ID, "owner")
		})
	}
	if cmd == "create-tenant" {
		flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
		sn := flags.String("sn", "", "租户编码")
		name := flags.String("name", "", "站名")
		admin := flags.String("admin", "", "本站根管理员账号")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		site, err := tenant.Create(ctx, db, *sn, *name, *admin, os.Getenv("TENANT_ADMIN_PASSWORD"))
		if err != nil {
			return err
		}
		logger.Info("tenant_provisioned", "tenant_id", site.ID, "sn", site.SN)
		return nil
	}
	if cmd == "enable-image" {
		flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
		sn := flags.String("sn", "", "租户编码")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if err := app.EnableImage(ctx, db, *sn); err != nil {
			return err
		}
		logger.Info("image_access_granted", "tenant", *sn)
		return nil
	}

	if cmd == "seed-demo" {
		if err := seedDemo(ctx, db); err != nil {
			return err
		}
		logger.Info("demo_seeded", "platform_admin", "admin", "tenant", "demo", "tenant_admin", "admin")
		return nil
	}
	if cmd == "worker" {
		serverCfg, err := config.ServerConfig()
		if err != nil {
			return err
		}
		logger.Info("worker_started")
		runner := worker.Runner{DB: db, Providers: provider.NewRegistry(provider.NewDemoProvider(), provider.NewModelGateAdapter("openai"), provider.NewModelGateAdapter("grok"), provider.NewModelGateAdapter("claude"), provider.NewModelGateAdapter("deepseek")), Log: logger, TokenKey: serverCfg.TokenKey}
		return runner.Run(ctx)
	}
	return serve(ctx, db, logger)
}

func serve(ctx context.Context, db *gorm.DB, logger *slog.Logger) error {
	cfg, err := config.ServerConfig()
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	cache := redis.NewClient(&redis.Options{Addr: cfg.RedisAddress, Password: cfg.RedisPassword, DialTimeout: 2 * time.Second, ContextTimeoutEnabled: true})
	defer cache.Close()
	server := &http.Server{
		Addr: cfg.Address, Handler: httpapi.New(db, pool, cache, cfg, logger),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	logger.Info("http_listening", "addr", listener.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		logger.Info("http_stopping")
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(deadline)
	}
}

// seedDemo idempotently creates the fixed initial accounts and demo data used
// by the default Docker Compose stack. Existing accounts are left untouched,
// so a password changed on first login is never reset by a restart.
func seedDemo(ctx context.Context, db *gorm.DB) error {
	password := os.Getenv("INITIAL_ADMIN_PASSWORD")
	if password == "" {
		password = "admin123456"
	}
	var admins int64
	if err := db.WithContext(ctx).Table("platform_admin").Where("account=?", "admin").Count(&admins).Error; err != nil {
		return err
	}
	if admins == 0 {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO platform_admin (account,password_hash,must_change_password,role) VALUES ('admin',?,1,'owner')", string(hash)).Error; err != nil {
				return err
			}
			var row struct{ ID int64 }
			if err := tx.Table("platform_admin").Select("id").Where("account='admin'").Take(&row).Error; err != nil {
				return err
			}
			return system.BindAdminRole(ctx, tx, system.PlatformScope(), "platform_admin", row.ID, "owner")
		})
		if err != nil {
			return err
		}
	}
	var tenants int64
	if err := db.WithContext(ctx).Table("tenant").Where("sn='demo'").Count(&tenants).Error; err != nil {
		return err
	}
	if tenants == 0 {
		if _, err := tenant.Create(ctx, db, "demo", "演示站", "admin", password); err != nil {
			return err
		}
		// Demo supply points so chat/image work out of the box; only on
		// first creation, restarts never refill.
		if err := db.WithContext(ctx).Exec("UPDATE tenant SET available_points=100000 WHERE sn='demo'").Error; err != nil {
			return err
		}
	}
	if err := app.EnableImage(ctx, db, "demo"); err != nil {
		return err
	}
	statements := []string{
		`INSERT INTO channel (code,name,provider_type,endpoint,secret_ref)
		 VALUES ('dev-demo-image','演示生图渠道','demo','https://example.invalid','demo')
		 ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)`,
		`INSERT INTO channel_spec (channel_id,app_code,spec_code,public_model,upstream_model)
		 VALUES (LAST_INSERT_ID(),'image','standard','演示生图模型','演示生图模型')
		 ON DUPLICATE KEY UPDATE id=id`,
		`INSERT INTO model_price (app_code,public_model,billing_mode,default_supply,default_retail,max_quantity)
		 VALUES ('image','演示生图模型','per_image',3,5,1)
		 ON DUPLICATE KEY UPDATE id=id`,
		`INSERT INTO channel (code,name,provider_type,endpoint,secret_ref)
		 VALUES ('dev-demo-chat','演示对话渠道','openai','https://example.invalid','demo')
		 ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)`,
		`INSERT INTO channel_spec (channel_id,app_code,spec_code,public_model,upstream_model)
		 VALUES (LAST_INSERT_ID(),'chat','chat','demo-chat','demo-chat')
		 ON DUPLICATE KEY UPDATE id=id`,
		`INSERT INTO model_price (app_code,public_model,billing_mode,default_supply,default_retail,max_quantity)
		 VALUES ('chat','demo-chat','usage',2,3,1)
		 ON DUPLICATE KEY UPDATE id=id`,
		`INSERT INTO tenant_app (tenant_id,app_code,granted,enabled)
		 SELECT id,'chat',1,1 FROM tenant WHERE sn='demo'
		 ON DUPLICATE KEY UPDATE granted=1,enabled=1`,
		`INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement)
		 SELECT p.tenant_id,p.id,a.app_code,JSON_OBJECT() FROM membership_plan p
		 JOIN tenant t ON t.id=p.tenant_id AND t.sn='demo'
		 JOIN app a ON a.app_code IN ('image','chat')
		 ON DUPLICATE KEY UPDATE entitlement=VALUES(entitlement)`,
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, statement := range statements {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
