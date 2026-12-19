package container

import (
	"context"
	"database/sql"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/hibiken/asynq"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
)

// OperationalMetricsReader binds a canonical candidate source explicitly.
// A configured source failure must never fall back to legacy telemetry.
type OperationalMetricsReader interface {
	ReadOperationalMetrics(context.Context) (v1candidate.RuntimeMetrics, error)
}

type Container struct {
	OperationalMetrics OperationalMetricsReader
	ManagedLogs        *logger.ManagedLogs
	Config             *config.Config
	DB                 *sql.DB
	Repo               *repository.Repository
	Services           *service.Services
	PayManager         *payment.Manager
	RemClient          *remapi.ClientExt
	AsynqClient        *asynq.Client
	State              *state.Manager
	HTTPClient         *http.Client
	Notifier           notifier.Notifier
	TeleBot            *tele.Bot
	SupportBot         *tele.Bot
	Storage            *storage.Manager
}

func NewContainer(
	cfg *config.Config,
	db *sql.DB,
	repo *repository.Repository,
	services *service.Services,
	payManager *payment.Manager,
	remClient *remapi.ClientExt,
	asynqClient *asynq.Client,
	sm *state.Manager,
	httpClient *http.Client,
	storageManager *storage.Manager,
) *Container {
	return &Container{
		Config:      cfg,
		DB:          db,
		Repo:        repo,
		Services:    services,
		PayManager:  payManager,
		RemClient:   remClient,
		AsynqClient: asynqClient,
		State:       sm,
		HTTPClient:  httpClient,
		Storage:     storageManager,
	}
}
