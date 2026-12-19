package repository

import (
	"context"
	"database/sql"
	"time"
)

type AdminUser struct {
	ID           int       `json:"id"`
	Login        string    `json:"login"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	Name         string    `json:"name"`
	TelegramID   int64     `json:"telegram_id"`
	CreatedAt    time.Time `json:"created_at"`
}

type AdminUserRepository interface {
	GetByLogin(ctx context.Context, login string) (*AdminUser, error)
	GetByID(ctx context.Context, id int) (*AdminUser, error)
	GetByTelegramID(ctx context.Context, tgID int64) (*AdminUser, error)
	Create(ctx context.Context, user *AdminUser) error
	ListAll(ctx context.Context) ([]AdminUser, error)
	Delete(ctx context.Context, id int) error
}

type adminUserRepo struct {
	db DBTX
}

func (r *adminUserRepo) GetByLogin(ctx context.Context, login string) (*AdminUser, error) {
	var u AdminUser
	err := r.db.QueryRowContext(ctx,
		"SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE login = $1",
		login,
	).Scan(&u.ID, &u.Login, &u.PasswordHash, &u.Role, &u.Name, &u.TelegramID, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *adminUserRepo) GetByID(ctx context.Context, id int) (*AdminUser, error) {
	var u AdminUser
	err := r.db.QueryRowContext(ctx,
		"SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE id = $1",
		id,
	).Scan(&u.ID, &u.Login, &u.PasswordHash, &u.Role, &u.Name, &u.TelegramID, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *adminUserRepo) GetByTelegramID(ctx context.Context, tgID int64) (*AdminUser, error) {
	if tgID == 0 {
		return nil, sql.ErrNoRows
	}
	var u AdminUser
	err := r.db.QueryRowContext(ctx,
		"SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE telegram_id = $1",
		tgID,
	).Scan(&u.ID, &u.Login, &u.PasswordHash, &u.Role, &u.Name, &u.TelegramID, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *adminUserRepo) Create(ctx context.Context, u *AdminUser) error {
	query := `
		INSERT INTO admin_users (login, password_hash, role, name, telegram_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`
	return r.db.QueryRowContext(ctx, query, u.Login, u.PasswordHash, u.Role, u.Name, u.TelegramID, time.Now().UTC()).Scan(&u.ID)
}

func (r *adminUserRepo) ListAll(ctx context.Context) ([]AdminUser, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT id, login, role, name, telegram_id, created_at FROM admin_users ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []AdminUser
	for rows.Next() {
		var u AdminUser
		if err := rows.Scan(&u.ID, &u.Login, &u.Role, &u.Name, &u.TelegramID, &u.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

func (r *adminUserRepo) Delete(ctx context.Context, id int) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM admin_users WHERE id = $1", id)
	return err
}
