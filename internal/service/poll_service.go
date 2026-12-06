package service

import (
	"PollsVoting/internal/model"
	"PollsVoting/internal/repository"
	"PollsVoting/internal/resilience"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Results are cached for 2 seconds (SIS #1: "result updates within 2s").
// The worker also deletes the key as soon as a new vote arrives (see cmd/worker).
const resultsCacheTTL = 2 * time.Second

type PollService struct {
	repo    *repository.PollRepository
	cache   *redis.Client // nil = no cache
	breaker *resilience.CircuitBreaker
}

func NewPollService(repo *repository.PollRepository, cache *redis.Client) *PollService {
	return &PollService{
		repo:    repo,
		cache:   cache,
		breaker: resilience.NewCircuitBreaker("redis", 5, 10*time.Second),
	}
}

func ResultsCacheKey(pollID int64) string {
	return fmt.Sprintf("results:poll:%d", pollID)
}

// getCachedResults returns nil when there is no cached value or Redis does not work.
func (s *PollService) getCachedResults(ctx context.Context, pollID int64) *model.PollResults {
	if s.cache == nil || !s.breaker.Allow() {
		return nil
	}

	// Redis must answer fast, otherwise we go to the database
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()

	data, err := s.cache.Get(ctx, ResultsCacheKey(pollID)).Bytes()
	if err == redis.Nil {
		s.breaker.Success() // cache miss, Redis itself is fine
		return nil
	}
	if err != nil {
		log.Printf("redis get failed: %v", err)
		s.breaker.Failure()
		return nil
	}
	s.breaker.Success()

	var results model.PollResults
	if err := json.Unmarshal(data, &results); err != nil {
		return nil
	}
	return &results
}

func (s *PollService) saveResultsToCache(ctx context.Context, results *model.PollResults) {
	if s.cache == nil || !s.breaker.Allow() {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()

	data, _ := json.Marshal(results)
	if err := s.cache.Set(ctx, ResultsCacheKey(results.PollID), data, resultsCacheTTL).Err(); err != nil {
		log.Printf("redis set failed: %v", err)
		s.breaker.Failure()
		return
	}
	s.breaker.Success()
}

func (s *PollService) GetPoll(
	ctx context.Context,
	id int64,
) (*model.PollWithOptions, error) {
	return s.repo.GetByID(ctx, id)
}

var ErrInvalidPoll = errors.New("invalid poll data")
var ErrNotPollOwner = errors.New("user is not the poll owner")

func (s *PollService) CreatePoll(
	ctx context.Context,
	ownerID int64,
	question string,
	allowAnonymous bool,
	options []string,
) (*model.PollWithOptions, error) {

	// Validate owner
	if ownerID <= 0 {
		return nil, fmt.Errorf(
			"%w: invalid owner ID", ErrInvalidPoll,
		)
	}

	// Validate question
	question = strings.TrimSpace(question)

	if question == "" {
		return nil, fmt.Errorf(
			"%w: question cannot be empty", ErrInvalidPoll,
		)
	}

	// Validate number of options
	if len(options) < 2 || len(options) > 10 {
		return nil, fmt.Errorf(
			"%w: provide 2 to 10 options", ErrInvalidPoll,
		)
	}

	// Validate each option
	for i, option := range options {
		options[i] = strings.TrimSpace(option)

		if options[i] == "" {
			return nil, fmt.Errorf(
				"%w: option cannot be empty", ErrInvalidPoll,
			)
		}
	}

	// Save to database
	return s.repo.Create(
		ctx,
		ownerID,
		question,
		allowAnonymous,
		options,
	)
}

func (s *PollService) ClosePoll(
	ctx context.Context,
	pollID int64,
	ownerID int64,
) (*model.Poll, error) {

	// Validate IDs
	if pollID <= 0 || ownerID <= 0 {
		return nil, fmt.Errorf(
			"%w: invalid poll or owner ID",
			ErrInvalidPoll,
		)
	}

	// Check if poll exists
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil {
		return nil, err
	}

	// Check ownership
	if poll.OwnerID != ownerID {
		return nil, ErrNotPollOwner
	}

	// Close poll
	return s.repo.Close(ctx, pollID, ownerID)
}

func (s *PollService) GetResults(
	ctx context.Context,
	pollID int64,
) (*model.PollResults, error) {

	if pollID <= 0 {
		return nil, ErrInvalidPoll
	}

	// Cache-aside: 1) try Redis
	if cached := s.getCachedResults(ctx, pollID); cached != nil {
		return cached, nil
	}

	// 2) cache miss: get poll with its options from database
	poll, err := s.repo.GetByID(ctx, pollID)
	if err != nil {
		return nil, err
	}

	results := &model.PollResults{
		PollID:         poll.ID,
		Question:       poll.Question,
		Status:         poll.Status,
		AllowAnonymous: poll.AllowAnonymous,
		Options:        make([]model.OptionResult, 0),
	}

	// Calculate total votes
	totalVotes := 0

	for _, option := range poll.Options {
		totalVotes += option.VoteCount
	}

	results.TotalVotes = totalVotes

	// Calculate results for each option
	for _, option := range poll.Options {
		percentage := 0.0

		if totalVotes > 0 {
			percentage = float64(option.VoteCount) /
				float64(totalVotes) * 100

			// Round to 2 decimal places
			percentage = math.Round(percentage*100) / 100
		}

		results.Options = append(
			results.Options,
			model.OptionResult{
				OptionID:   option.ID,
				OptionText: option.OptionText,
				VoteCount:  option.VoteCount,
				Percentage: percentage,
			},
		)
	}

	// 3) save to Redis for the next readers
	s.saveResultsToCache(ctx, results)

	return results, nil
}
