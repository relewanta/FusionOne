package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetDaysWord(t *testing.T) {
	tests := []struct {
		days     int
		expected string
	}{
		{1, "день"},
		{21, "день"},
		{101, "день"},
		{2, "дня"},
		{3, "дня"},
		{4, "дня"},
		{22, "дня"},
		{5, "дней"},
		{11, "дней"},
		{12, "дней"},
		{15, "дней"},
		{100, "дней"},
		{111, "дней"},
	}

	for _, tt := range tests {
		result := GetDaysWord(tt.days)
		assert.Equal(t, tt.expected, result, "Ошибка для %d дней", tt.days)
	}
}

func TestFormatDaysLeft(t *testing.T) {
	assert.Equal(t, "остался 1 день", FormatDaysLeft(1))
	assert.Equal(t, "осталось 2 дня", FormatDaysLeft(2))
	assert.Equal(t, "осталось 5 дней", FormatDaysLeft(5))
	assert.Equal(t, "осталось 11 дней", FormatDaysLeft(11))
	assert.Equal(t, "остался 21 день", FormatDaysLeft(21))
	assert.Equal(t, "осталось 25 дней", FormatDaysLeft(25))
}

func TestRandString(t *testing.T) {
	s1 := RandString(16)
	s2 := RandString(16)

	assert.Len(t, s1, 16)
	assert.Len(t, s2, 16)
	assert.NotEqual(t, s1, s2, "Рандомные строки не должны совпадать")
}

func TestRandHex(t *testing.T) {
	h1 := RandHex(15)
	h2 := RandHex(15)

	assert.Len(t, h1, 15)
	assert.Len(t, h2, 15)
	assert.NotEqual(t, h1, h2, "Рандомные hex-строки не должны совпадать")
}
