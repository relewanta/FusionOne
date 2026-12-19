package repository

import (
	"context"
	"database/sql"
)

type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

type Repository struct {
	conn       *sql.DB
	db         DBTX
	User       UserRepository
	Payment    PaymentRepository
	Promocode  PromocodeRepository
	Settings   SettingsRepository
	Ticket     TicketRepository
	Mailing    MailingRepository
	AdminUser  AdminUserRepository
	Stats      StatsRepository
	File       FileRepository
	Benefit    BenefitRepository
	Automation AutomationRepository
	Tariff     TariffRepository
	Bypass     *BypassRepository
}

func New(conn *sql.DB) *Repository {
	return newRepository(conn, conn)
}

// Keep transaction-scoped and connection-scoped repositories wired identically.
// Every subrepository must use executor, never silently escape to conn.
func newRepository(conn *sql.DB, executor DBTX) *Repository {
	return &Repository{
		conn:       conn,
		db:         executor,
		User:       &userRepo{db: executor},
		Payment:    &paymentRepo{db: executor},
		Promocode:  &promocodeRepo{db: executor},
		Settings:   &settingsRepo{db: executor},
		Ticket:     &ticketRepo{db: executor},
		Mailing:    &mailingRepo{db: executor},
		AdminUser:  &adminUserRepo{db: executor},
		Stats:      &statsRepo{db: executor},
		File:       &fileRepo{db: executor},
		Benefit:    &benefitRepo{db: executor},
		Automation: &automationRepo{db: executor},
		Tariff:     &tariffRepo{db: executor},
		Bypass:     &BypassRepository{db: executor},
	}
}

func (r *Repository) WithTx(ctx context.Context, fn func(txRepo *Repository) error) error {
	var tx *sql.Tx
	var err error
	if connection, ok := r.db.(*sql.Conn); ok {
		tx, err = connection.BeginTx(ctx, nil)
	} else {
		tx, err = r.conn.BeginTx(ctx, nil)
	}
	if err != nil {
		return err
	}
	defer tx.Rollback() // Also release the transaction if fn panics.
	if err := fn(newRepository(r.conn, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) DB() *sql.DB {
	return r.conn
}
