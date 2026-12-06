package main

// Kafka consumer: reads vote events and deletes the cached results of that poll,
// so the next GET /results reads fresh numbers from PostgreSQL.
//
// Delivery is at-least-once: the offset is committed AFTER the work is done.
// If the worker crashes before the commit, the event is read again. That is safe,
// because deleting a cache key twice gives the same result (idempotent consumer, lecture 9).

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"PollsVoting/internal/service"

	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
)

func main() {
	brokers := os.Getenv("KAFKA_BROKERS")
	redisAddr := os.Getenv("REDIS_ADDR")
	if brokers == "" || redisAddr == "" {
		log.Fatal("KAFKA_BROKERS and REDIS_ADDR must be set")
	}

	cache := redis.NewClient(&redis.Options{Addr: redisAddr})
	defer cache.Close()

	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:  strings.Split(brokers, ","),
		Topic:    "votes",
		GroupID:  "results-cache-updater", // consumer group: partitions are shared between workers
		MinBytes: 1,
		MaxBytes: 10e6,
	})
	defer reader.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	log.Println("Worker started, reading topic votes")

	for {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				log.Println("Worker stopped")
				return
			}
			log.Printf("fetch failed: %v", err)
			time.Sleep(2 * time.Second)
			continue
		}

		var event service.VoteEvent
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			// bad message (poison message): log it and skip it, do not block the partition
			log.Printf("skip bad message at offset %d: %v", msg.Offset, err)
			reader.CommitMessages(ctx, msg)
			continue
		}

		// Delete the cached results. If Redis is down, retry until it works:
		// the offset is not committed before that, so no event is lost.
		for {
			err := cache.Del(ctx, service.ResultsCacheKey(event.PollID)).Err()
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				return
			}
			log.Printf("redis del failed, retry in 1s: %v", err)
			time.Sleep(1 * time.Second)
		}

		if err := reader.CommitMessages(ctx, msg); err != nil {
			log.Printf("commit failed: %v", err)
		}
	}
}
