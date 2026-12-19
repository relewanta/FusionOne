package config

import (
	"os"
	"strconv"
)

// Conservative process defaults; release capacity still requires measured sizing.
// One backend and its workers share this pool. Replica pools need a joint budget.
func loadDBPoolSettings() (open, idle, reserve int) {
	read := func(key string, fallback int) int {
		value := os.Getenv(key)
		if value == "" {
			return fallback
		}
		n, err := strconv.Atoi(value)
		if err != nil {
			panic("invalid database pool setting: " + key)
		}
		return n
	}
	open = read("DB_MAX_OPEN_CONNS", 16)
	idle = read("DB_MAX_IDLE_CONNS", 4)
	reserve = read("DB_OPERATIONAL_RESERVE", 8)
	// Startup holds a migration advisory-lock connection and executes SQL on another.
	if open < 2 || idle < 0 || idle > open || reserve < 1 {
		panic("database pool requires open>=2, 0<=idle<=open and operational reserve>=1")
	}
	return
}
