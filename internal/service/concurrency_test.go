package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"remnawave-fusion/internal/state"
)

// An unset optional integration binding is a visible skip; the mandatory
// controller rejects every skip. A configured but unreachable Redis is FAIL.
// No localhost fallback, shared DB flush or scan is permitted here.
func concurrencyRedis(t *testing.T) *state.Manager {
	t.Helper()
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; isolated Redis required")
	}
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, sm.Client().Ping(ctx).Err(), "configured integration Redis unavailable")
	return sm
}

// Тест 1: Защита от Brute-force OTP при конкурентных (одновременных) запросах
func TestConcurrency_VerifyOTP_Bruteforce(t *testing.T) {
	sm := concurrencyRedis(t)

	ctx := context.Background()
	email := "concurrent-" + uuid.NewString() + "@example.test"
	correctCode := "123456"

	// Устанавливаем код
	err := sm.Client().Set(ctx, "otp:"+email, correctCode, 10*time.Minute).Err()
	assert.NoError(t, err)

	authSvc := NewAuthService(nil, sm, nil, nil) // Mock repo & fraud svc for this specific test

	var wg sync.WaitGroup
	var successCount int32
	var failCount int32

	// Эмулируем атаку: 50 одновременных горутин пытаются угадать код (вводят неверный)
	// Ожидаемый результат: только первые 3 должны получить "неверный код",
	// остальные 47 должны получить "слишком много попыток", а код должен быть удален.
	workers := 50
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			ok, err := authSvc.VerifyOTP(ctx, email, "000000") // Неверный код
			if ok {
				atomic.AddInt32(&successCount, 1)
			} else if err != nil {
				atomic.AddInt32(&failCount, 1)
			}
		}()
	}

	wg.Wait()

	assert.Equal(t, int32(0), successCount, "Ни одна попытка с неверным кодом не должна пройти")
	assert.Equal(t, int32(50), failCount, "Все 50 попыток должны завершиться ошибкой")

	// Проверяем, что код действительно удален из Redis после 3 ошибок
	_, err = sm.Client().Get(ctx, "otp:"+email).Result()
	assert.Error(t, err, "Код должен быть удален из Redis после 3 неудачных попыток")
}

// Тест 2: Distributed Lock при слиянии аккаунтов (Account Merge Farming)
func TestConcurrency_AccountMerge_Locks(t *testing.T) {
	sm := concurrencyRedis(t)

	ctx := context.Background()
	primaryID := uuid.New()
	secondaryID := uuid.New()

	linkSvc := NewAccountLinkService(nil, sm, nil, nil)

	var wg sync.WaitGroup
	var successLocks int32
	var failedLocks int32

	// All contenders try while the winner keeps its lease; no scheduler timing assumption.
	start := make(chan struct{})
	release := make(chan struct{})
	attempted := make(chan struct{}, 20)
	// 20 горутин пытаются одновременно заблокировать одни и те же 2 аккаунта для слияния
	workers := 20
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			unlock, err := linkSvc.lockUsers(ctx, primaryID, secondaryID)
			if err == nil {
				atomic.AddInt32(&successLocks, 1)
				attempted <- struct{}{}
				<-release
				unlock()
			} else {
				atomic.AddInt32(&failedLocks, 1)
				attempted <- struct{}{}
			}
		}()
	}

	close(start)
	for range workers {
		<-attempted
	}
	close(release)
	wg.Wait()

	// Ожидаемый результат: только 1 горутина смогла захватить лок, остальные 19 получили отказ
	assert.Equal(t, int32(1), successLocks, "Только один процесс слияния может идти одновременно")
	assert.Equal(t, int32(19), failedLocks, "Остальные процессы должны получить ошибку блокировки")
}

// Тест 3: Rate Limiter
func TestConcurrency_RateLimiter(t *testing.T) {
	sm := concurrencyRedis(t)

	ip := uuid.NewString()
	t.Cleanup(func() { sm.Client().Del(context.Background(), "test_limit:"+ip) })
	limit := 10

	var wg sync.WaitGroup
	var allowed int32
	var blocked int32

	// Отправляем 50 запросов при лимите 10 в минуту
	workers := 50
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if sm.IncrementRateLimit("test_limit:"+ip, limit, 1*time.Minute) {
				atomic.AddInt32(&allowed, 1)
			} else {
				atomic.AddInt32(&blocked, 1)
			}
		}()
	}

	wg.Wait()

	assert.Equal(t, int32(limit), allowed, "Должно быть разрешено ровно столько запросов, каков лимит")
	assert.Equal(t, int32(workers-limit), blocked, "Остальные запросы должны быть заблокированы")
}
