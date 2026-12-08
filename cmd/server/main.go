package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"transcraft/internal/access"
	"transcraft/internal/auth"
	"transcraft/internal/config"
	"transcraft/internal/data"
	"transcraft/internal/httpapi"
	"transcraft/internal/migration"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
	"transcraft/internal/translation"
	"transcraft/internal/vcs"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := data.OpenDB(cfg.Database)
	if err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		log.Fatalf("自动迁移数据库表结构失败: %v", err)
	}

	redisClient, err := data.OpenRedis(ctx, cfg.Redis)
	if err != nil {
		log.Fatalf("初始化 Redis 失败: %v", err)
	}

	cipher, err := secret.NewAESGCMCipher(cfg.Security.EncryptionKey)
	if err != nil {
		log.Fatalf("初始化加密器失败: %v", err)
	}
	if cfg.Security.EncryptionKey == "transcraft-dev-encryption-key-change-me" {
		log.Println("警告: 当前仍在使用示例加密密钥 security.encryption_key，生产部署前请务必修改")
	}

	userStore := store.NewUserStore(db)
	adminStore := store.NewAdminStore(db)
	projectStore := store.NewProjectStore(db)
	partStore := store.NewPartStore(db)
	translationStore := store.NewTranslationStore(db)
	migrationTaskStore := store.NewMigrationTaskStore(db)
	if err := migrationTaskStore.MarkStaleRunningFailed(ctx); err != nil {
		log.Printf("清理中断的 Weblate 迁移任务状态失败: %v", err)
	}
	accessChecker := access.NewChecker(projectStore, partStore)
	translationEngine := translation.NewEngine(projectStore, partStore, translationStore, accessChecker)
	migrator := migration.NewMigrator(
		migration.NewHTTPWeblateClient(),
		userStore,
		projectStore,
		partStore,
		translationStore,
		migrationTaskStore,
	)
	partSyncer := vcs.NewPartSyncer(
		projectStore,
		partStore,
		translationStore,
		cipher,
		redisClient,
		vcs.NewCommandGitRunner(),
		vcs.NewHTTPPullRequestHost(""),
		vcs.SyncerOptions{
			WorkspaceDir:    cfg.Git.WorkspaceDir,
			AuthorName:      cfg.Git.AuthorName,
			AuthorEmail:     cfg.Git.AuthorEmail,
			SiteGitHubToken: cfg.Git.GitHubToken,
			Admin:           adminStore,
		},
	)
	sessionStore := auth.NewRedisSessionStore(redisClient)
	mailer := auth.NewMailer(cfg.SMTP, adminStore, cipher, nil)
	githubClient := auth.NewGitHubClient("", "")
	sessionTTL := time.Duration(cfg.Security.SessionTTLHours) * time.Hour
	authenticator := auth.NewAuthenticator(userStore, adminStore, sessionStore, mailer, cipher, githubClient, sessionTTL)

	srv := httpapi.NewServer(cfg.Server.Address, &httpapi.Deps{
		DB:           db,
		Redis:        redisClient,
		Users:        userStore,
		Admin:        adminStore,
		Projects:     projectStore,
		Parts:        partStore,
		Trans:        translationEngine,
		VCS:          partSyncer,
		Migrations:   migrator,
		Access:       accessChecker,
		Auth:         authenticator,
		Mailer:       mailer,
		PublicURL:    cfg.Server.PublicURL,
		TrustedProxy: cfg.Server.TrustedProxy,
		ServerAddr:   cfg.Server.Address,
	})
	go srv.Spin()

	log.Printf("服务已启动，监听 %s", cfg.Server.Address)
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("服务关闭异常: %v", err)
	}
	if err := redisClient.Close(); err != nil {
		log.Printf("关闭 Redis 客户端异常: %v", err)
	}
	if sqlDB, dbErr := db.DB(); dbErr != nil {
		log.Printf("获取底层数据库连接异常: %v", dbErr)
	} else if err := sqlDB.Close(); err != nil {
		log.Printf("关闭数据库连接异常: %v", err)
	}
	log.Println("服务已停止")
}
