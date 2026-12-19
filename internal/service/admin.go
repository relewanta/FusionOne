package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/repository"
)

type AdminService struct {
	repo *repository.Repository
}

func NewAdminService(repo *repository.Repository) *AdminService {
	return &AdminService{repo: repo}
}

func (s *AdminService) CreateTeamMember(ctx context.Context, login, password, role, name string, telegramID int64) error {
	u, err := prepareTeamMember(login, password, role, name, telegramID)
	if err != nil {
		return err
	}

	return s.repo.AdminUser.Create(ctx, u)
}

// Validation messages contain only rule descriptions, never submitted values.
type TeamValidationError struct{ error }

func prepareTeamMember(login, password, role, name string, telegramID int64) (*repository.AdminUser, error) {
	login = strings.TrimSpace(login)
	name = strings.TrimSpace(name)

	if !regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,64}$`).MatchString(login) {
		return nil, &TeamValidationError{fmt.Errorf("логин: 3–64 латинских буквы, цифры, точки, дефисы или подчёркивания")}
	}
	if utf8.RuneCountInString(password) < 12 || len(password) > 72 {
		return nil, &TeamValidationError{fmt.Errorf("пароль: не менее 12 символов и не более 72 байт")}
	}
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return nil, &TeamValidationError{fmt.Errorf("укажите имя сотрудника до 100 символов")}
	}
	if role != "admin" && role != "moderator" {
		return nil, &TeamValidationError{fmt.Errorf("неверная роль доступа")}
	}
	if telegramID < 0 || telegramID > 9007199254740991 {
		return nil, &TeamValidationError{fmt.Errorf("неверный Telegram ID")}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("ошибка шифрования пароля: %w", err)
	}

	u := &repository.AdminUser{
		Login:        login,
		PasswordHash: string(hash),
		Role:         role,
		Name:         strings.TrimSpace(name),
		TelegramID:   telegramID,
	}
	return u, nil
}
func (s *AdminService) CreateOwnerTeamMember(ctx context.Context, login, password, role, name string, telegramID int64) error {
	u, err := prepareTeamMember(login, password, role, name, telegramID)
	if err != nil {
		return err
	}
	return s.repo.CreateOwnerTeamMember(ctx, u)
}
