package main

import (
	"backendphotobooth/config"
	"backendphotobooth/database"
	"backendphotobooth/handlers"
	"backendphotobooth/routes"
	"backendphotobooth/services"
	"backendphotobooth/utils"
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
)

type AppContainer struct {
	Config            *config.Config
	Storage           *services.StorageService
	ImageProcessor    *services.ImageProcessor
	GoPayQRIS         *services.GoPayQRISService
	Payment           *services.PaymentService
	TemplateProcessor *services.TemplateProcessor
	Redis             *services.RedisService
	Queue             *services.QueueService
	Session           *services.SessionService
	WSHub             *services.Hub
}

func initServices(cfg *config.Config) *AppContainer {
	redisService, err := services.NewRedisService(cfg)
	if err != nil {
		if cfg.Server.Environment == "release" {
			log.Fatalf("Failed to initialize Redis in release mode: %v", err)
		}
		log.Printf("Redis unavailable, continuing without Redis-backed rate limits and queue: %v", err)
	}

	storageService := services.NewStorageService(cfg)
	imageProcessor := services.NewImageProcessor(storageService)
	goPayQRISService := services.NewGoPayQRISService(cfg)
	sessionService := services.NewSessionService()
	paymentService := services.NewPaymentService(database.DB, goPayQRISService, sessionService)
	templateProcessor := services.NewTemplateProcessor("./uploads/templates")
	queueService := services.NewQueueService(redisService)

	wsHub := services.NewHub()
	go wsHub.Run()

	return &AppContainer{
		Config:            cfg,
		Storage:           storageService,
		ImageProcessor:    imageProcessor,
		GoPayQRIS:         goPayQRISService,
		Payment:           paymentService,
		TemplateProcessor: templateProcessor,
		Redis:             redisService,
		Queue:             queueService,
		Session:           sessionService,
		WSHub:             wsHub,
	}
}

func main() {
	// Load configuration
	cfg := config.LoadConfig()

	// Initialize Logger
	utils.InitLogger(cfg.Server.Environment)
	defer func() { _ = utils.Logger.Sync() }()

	// Set Gin mode
	gin.SetMode(cfg.Server.Environment)

	// Initialize database
	if err := database.InitDatabase(cfg); err != nil {
		log.Fatal("Failed to initialize database:", err)
	}

	// Initialize services via AppContainer
	container := initServices(cfg)

	// Initialize handlers
	authHandler := handlers.NewAuthHandler(container.Config, container.Redis)
	templateHandler := handlers.NewTemplateHandler(container.Storage)
	templateAdminHandler := handlers.NewTemplateAdminHandler(container.Storage, container.TemplateProcessor)
	photoHandler := handlers.NewPhotoHandler(container.Storage, container.ImageProcessor, container.Queue, container.Session)
	paymentHandler := handlers.NewPaymentHandler(container.Config)
	goPayHandler := handlers.NewGoPayHandler(container.Config, container.GoPayQRIS, container.Payment, container.WSHub)
	adminHandler := handlers.NewAdminHandler(container.Redis, container.GoPayQRIS)
	sessionHandler := handlers.NewSessionHandler(container.Session)
	searchHandler := handlers.NewSearchHandler()
	promoHandler := handlers.NewPromoHandler()
	twoFAHandler := handlers.NewTwoFAHandler(container.Config)
	auditHandler := handlers.NewAuditHandler()
	docsHandler := handlers.NewDocsHandler()
	wsHandler := handlers.NewWebSocketHandler(container.WSHub)

	// Setup Router
	router := routes.SetupRouter(container.Config,
		authHandler, templateHandler, templateAdminHandler,
		photoHandler, paymentHandler, goPayHandler,
		adminHandler, sessionHandler, searchHandler,
		promoHandler, twoFAHandler, auditHandler, docsHandler, wsHandler, container.WSHub,
		container.Redis,
	)

	// Configure HTTP Server
	srv := &http.Server{
		Addr:         ":" + cfg.Server.Port,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Initializing the server in a goroutine so that
	// it won't block the graceful shutdown handling below
	go func() {
		log.Printf("🚀 Server starting on port %s", cfg.Server.Port)
		log.Printf("📝 Environment: %s", cfg.Server.Environment)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("❌ Failed to listen: %s\n", err)
		}
	}()

	// Wait for interrupt signal to gracefully shutdown the server with
	// a timeout of 30 seconds.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("⚠️  Shutting down server...")

	// The context is used to inform the server it has 30 seconds to finish
	// the request it is currently handling
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatal("❌ Server forced to shutdown: ", err)
	}

	// Close database connection
	if db, err := database.DB.DB(); err == nil {
		log.Println("📦 Closing database connection...")
		db.Close()
	}

	// Close Redis connection
	if container.Redis != nil {
		log.Println("🔑 Closing Redis connection...")
		container.Redis.Client().Close()
	}

	log.Println("✅ Server exiting")
}
