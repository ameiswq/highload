package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"PollsVoting/internal/handler"
	"PollsVoting/internal/repository"
	"PollsVoting/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
)

func main() {
	if err := godotenv.Load(); err != nil {
		log.Println("Using system environment variables")
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)

	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		cancel()
		log.Fatal(err)
	}
	defer db.Close()

	err = db.Ping(ctx)
	cancel()
	if err != nil {
		log.Fatal("Database connection failed: ", err)
	}

	log.Println("Connected to PostgreSQL")

	// Redis (optional): REDIS_ADDR=redis:6379
	var cache *redis.Client
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		cache = redis.NewClient(&redis.Options{Addr: addr})
		defer cache.Close()
		log.Println("Redis cache enabled:", addr)
	}

	// Kafka (optional): KAFKA_BROKERS=kafka:9092
	var producer *kafka.Writer
	if brokers := os.Getenv("KAFKA_BROKERS"); brokers != "" {
		producer = &kafka.Writer{
			Addr:                   kafka.TCP(strings.Split(brokers, ",")...),
			Topic:                  "votes",
			Balancer:               &kafka.Hash{},    // partition by key (poll id)
			RequiredAcks:           kafka.RequireAll, // acks=all (lecture 9)
			BatchTimeout:           5 * time.Millisecond,
			AllowAutoTopicCreation: true,
		}
		defer producer.Close()
		log.Println("Kafka producer enabled:", brokers)
	}

	pollRepo := repository.NewPollRepository(db)
	pollService := service.NewPollService(pollRepo, cache)
	pollHandler := handler.NewPollHandler(pollService)
	voteRepo := repository.NewVoteRepository(db)
	voteService := service.NewVoteService(voteRepo, producer)
	voteHandler := handler.NewVoteHandler(voteService)
	router := gin.Default()

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "ok",
		})
	})
	router.GET("/health/protocol", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"protocol": c.Request.Proto,
		})
	})

	router.GET("/health/db", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(
			c.Request.Context(),
			2*time.Second,
		)
		defer cancel()

		if err := db.Ping(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"database": "disconnected",
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"database": "connected",
		})
	})

	router.POST("/v1/polls", pollHandler.CreatePoll)
	router.GET("/v1/polls/:id", pollHandler.GetPoll)
	router.PATCH("/v1/polls/:id", pollHandler.ClosePoll)
	router.POST("/v1/polls/:id/votes", voteHandler.CastVote)
	router.GET("/v1/polls/:id/results", pollHandler.GetResults)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      7 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Run the server in the background
	go func() {
		var err error
		certFile := os.Getenv("TLS_CERT") // e.g. certs/localhost.pem (local HTTPS run, SIS #2)
		keyFile := os.Getenv("TLS_KEY")
		if certFile != "" {
			log.Printf("HTTPS REST API running on port %s", port)
			err = server.ListenAndServeTLS(certFile, keyFile)
		} else {
			log.Printf("HTTP REST API running on port %s", port)
			err = server.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// Graceful shutdown: Kubernetes sends SIGTERM when it removes a pod (for example when
	// the autoscaler scales down). We stop taking new requests and let running ones finish.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("Shutting down...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Println("Shutdown error:", err)
	}
}
