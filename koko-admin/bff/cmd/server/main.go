package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/agora"
	"koko-admin-bff/internal/auth"
	"koko-admin-bff/internal/config"
	"koko-admin-bff/internal/delta"
	"koko-admin-bff/internal/handler"
	"koko-admin-bff/internal/model"
	"koko-admin-bff/internal/router"
	"koko-admin-bff/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	cfg := config.Load()
	if cfg.MongoURI == "" {
		log.Error("MONGO_URI 未配置，无法启动")
		os.Exit(1)
	}
	if cfg.JWTSecret == "" {
		log.Error("JWT_SECRET 未配置，无法启动")
		os.Exit(1)
	}

	ctx := context.Background()

	client, err := store.Connect(ctx, cfg.MongoURI)
	if err != nil {
		log.Error("连接 MongoDB 失败", "error", err)
		os.Exit(1)
	}
	log.Info("MongoDB 已连接")

	adminUsers := client.Database(cfg.AdminDB).Collection("admin_users")
	auditLogs := client.Database(cfg.AdminDB).Collection("audit_logs")

	bootstrapAdmin(ctx, cfg, adminUsers, log)

	ag := agora.New(cfg.AgoraAPIBase, cfg.AgoraAppID, cfg.AgoraCustomerID, cfg.AgoraCustomerSecret)
	if ag == nil {
		log.Warn("AGORA_APP_ID/AGORA_CUSTOMER_ID/AGORA_CUSTOMER_SECRET 未配置完整，语音房管理不可用")
	}

	deps := handler.Deps{
		Withdrawals: delta.New(cfg.WithdrawalBaseURL, cfg.WithdrawalAdminToken, "X-Withdrawal-Admin-Token"),
		Cfg:         cfg,
		Log:         log,
		Mongo:       client,
		Delta:       delta.New(cfg.DeltaBaseURL, cfg.DeltaAdminToken, cfg.DeltaTokenHeader),
		Autumn:      delta.New(cfg.AutumnBaseURL, cfg.DeltaAdminToken, cfg.DeltaTokenHeader),
		LinkSprite:  delta.New(cfg.LinkSpriteBaseURL, cfg.LinkSpriteAPIKey, "X-API-Key"),
		Minio:       connectMinio(cfg, log),
		Agora:       ag,
	}

	inventoryCtx, cancelInventory := context.WithTimeout(ctx, 30*time.Second)
	err = deps.Seed888Inventory(inventoryCtx)
	cancelInventory()
	if err != nil {
		log.Error("初始化 888 商店库存失败", "error", err)
		os.Exit(1)
	}

	if cfg.Store888SalesEnabled {
		topologyCtx, cancelTopology := context.WithTimeout(ctx, 5*time.Second)
		var topology struct {
			ReplicaSet string `bson:"setName"`
			Message    string `bson:"msg"`
		}
		err = client.Database("admin").RunCommand(topologyCtx, bson.D{{Key: "hello", Value: 1}}).Decode(&topology)
		cancelTopology()
		deps.Store888Purchases = err == nil && (topology.ReplicaSet != "" || topology.Message == "isdbgrid")
		if !deps.Store888Purchases {
			log.Warn("MongoDB 事务不可用，888 商店仅开放浏览", "error", err)
		}
	} else {
		log.Info("888 商店开售开关关闭，仅开放浏览")
	}

	r := router.New(deps, auditLogs, adminUsers)
	log.Info("koko-admin 启动", "port", cfg.Port)
	if err := r.Run(":" + cfg.Port); err != nil {
		log.Error("HTTP 服务退出", "error", err)
		os.Exit(1)
	}
}

// connectMinio 按配置连接对象存储；未配置凭据时返回 nil（删除附件仅清索引并提示）。
func connectMinio(cfg *config.Config, log *slog.Logger) *minio.Client {
	if cfg.MinioAccessKey == "" || cfg.MinioSecretKey == "" {
		log.Warn("MINIO_ACCESS_KEY/MINIO_SECRET_KEY 未配置，媒体删除将只清理索引不清对象")
		return nil
	}
	lookup := minio.BucketLookupPath
	if !cfg.MinioPathStyle {
		lookup = minio.BucketLookupDNS
	}
	mc, err := minio.New(cfg.MinioEndpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.MinioAccessKey, cfg.MinioSecretKey, ""),
		Secure:       cfg.MinioUseSSL,
		Region:       cfg.MinioRegion,
		BucketLookup: lookup,
	})
	if err != nil {
		log.Error("对象存储客户端初始化失败", "error", err)
		return nil
	}
	log.Info("对象存储客户端已初始化",
		"endpoint", cfg.MinioEndpoint,
		"bucket", cfg.MinioBucket,
		"region", cfg.MinioRegion,
		"ssl", cfg.MinioUseSSL,
		"path_style", cfg.MinioPathStyle)
	return mc
}

// bootstrapAdmin 保证 username 唯一索引存在；
// 若配置了 BOOTSTRAP_ADMIN_* 且账号表为空，创建首个 super_admin（幂等）。
func bootstrapAdmin(ctx context.Context, cfg *config.Config, col *mongo.Collection, log *slog.Logger) {
	indexCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	_, err := col.Indexes().CreateOne(indexCtx, mongo.IndexModel{
		Keys:    bson.D{{Key: "username", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		log.Warn("创建 admin_users 唯一索引失败（可能已存在）", "error", err)
	}

	if cfg.BootstrapUsername == "" || cfg.BootstrapPassword == "" {
		return
	}

	countCtx, cancelCount := context.WithTimeout(ctx, 5*time.Second)
	defer cancelCount()
	n, err := col.CountDocuments(countCtx, bson.M{})
	if err != nil {
		log.Warn("统计后台账号失败，跳过种子", "error", err)
		return
	}
	if n > 0 {
		return
	}

	hash, err := auth.HashPassword(cfg.BootstrapPassword)
	if err != nil {
		log.Error("种子超管密码哈希失败", "error", err)
		return
	}
	_, err = col.InsertOne(ctx, model.AdminUser{
		ID:           model.NewID(),
		Username:     cfg.BootstrapUsername,
		PasswordHash: hash,
		Role:         model.RoleSuperAdmin,
		CreatedAt:    time.Now().UTC(),
	})
	if err != nil {
		log.Error("种子超管创建失败", "error", err)
		return
	}
	log.Info("已创建初始超级管理员，请尽快登录并在生产环境清空 BOOTSTRAP_ADMIN_* 环境变量",
		"username", cfg.BootstrapUsername)
}
