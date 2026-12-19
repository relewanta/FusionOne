package service

import (
	"context"
	"encoding/json"
	"time"

	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

const adminStatsCacheKey = "admin:stats:summary"
const adminStatsCacheTTL = 3 * time.Minute

type StatsService struct {
	repo  *repository.Repository
	state *state.Manager
}

func NewStatsService(repo *repository.Repository, state *state.Manager) *StatsService {
	return &StatsService{
		repo:  repo,
		state: state,
	}
}

func (s *StatsService) GetAdminStats(ctx context.Context) (*repository.AdminStats, error) {
	if s.state != nil && s.state.Client() != nil {
		cachedVal, err := s.state.Client().Get(ctx, adminStatsCacheKey).Result()
		if err == nil && cachedVal != "" {
			var cachedStats repository.AdminStats
			if err := json.Unmarshal([]byte(cachedVal), &cachedStats); err == nil {
				return &cachedStats, nil
			}
		}
	}

	stats, err := s.repo.Stats.GetAdminStats(ctx)
	if err != nil {
		return nil, err
	}

	if s.state != nil && s.state.Client() != nil && stats != nil {
		if data, err := json.Marshal(stats); err == nil {
			_ = s.state.Client().Set(ctx, adminStatsCacheKey, data, adminStatsCacheTTL).Err()
		}
	}

	return stats, nil
}
