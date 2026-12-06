package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"PollsVoting/internal/model"
	"PollsVoting/internal/repository"
	"PollsVoting/internal/resilience"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
)

var ErrInvalidVote = errors.New("invalid vote request")

// VoteEvent is sent to the Kafka topic "votes" after a vote is saved.
type VoteEvent struct {
	VoteID   int64     `json:"vote_id"`
	PollID   int64     `json:"poll_id"`
	OptionID int64     `json:"option_id"`
	UserID   int64     `json:"user_id"`
	VotedAt  time.Time `json:"voted_at"`
}

type VoteService struct {
	repo     *repository.VoteRepository
	producer *kafka.Writer // nil = no Kafka
	breaker  *resilience.CircuitBreaker
}

func NewVoteService(
	repo *repository.VoteRepository,
	producer *kafka.Writer,
) *VoteService {
	return &VoteService{
		repo:     repo,
		producer: producer,
		breaker:  resilience.NewCircuitBreaker("kafka", 5, 10*time.Second),
	}
}

// publishVoteEvent sends the event to Kafka. The vote is already committed in PostgreSQL,
// so if Kafka is down we only log the error: the user still gets "201 Created".
func (s *VoteService) publishVoteEvent(ctx context.Context, event VoteEvent) {
	if s.producer == nil || !s.breaker.Allow() {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	data, _ := json.Marshal(event)
	err := s.producer.WriteMessages(ctx, kafka.Message{
		Key:   []byte(strconv.FormatInt(event.PollID, 10)), // same poll -> same partition -> same order
		Value: data,
	})
	if err != nil {
		log.Printf("kafka publish failed: %v", err)
		s.breaker.Failure()
		return
	}
	s.breaker.Success()
}

func (s *VoteService) CastVote(
	ctx context.Context,
	pollID int64,
	userID int64,
	optionID int64,
	idempotencyKey string,
) (*model.CastVoteResult, error) {

	// Validate IDs
	if pollID <= 0 || userID <= 0 || optionID <= 0 {
		return nil, ErrInvalidVote
	}

	// Validate idempotency key
	idempotencyKey = strings.TrimSpace(idempotencyKey)

	parsedKey, err := uuid.Parse(idempotencyKey)
	if err != nil {
		return nil, ErrInvalidVote
	}

	// Save the vote in PostgreSQL (one transaction, as in SIS #2)
	result, err := s.repo.CastVote(
		ctx,
		pollID,
		userID,
		optionID,
		parsedKey.String(),
	)
	if err != nil {
		return nil, err
	}

	// A replayed request was already published the first time
	if !result.Replayed {
		s.publishVoteEvent(ctx, VoteEvent{
			VoteID:   result.VoteID,
			PollID:   pollID,
			OptionID: optionID,
			UserID:   userID,
			VotedAt:  time.Now(),
		})
	}

	return result, nil
}
