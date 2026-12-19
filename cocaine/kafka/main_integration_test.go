//go:build integration

package kafka

import (
	"os"
	"testing"

	"github.com/joho/godotenv"
)

// TestMain loads cocaine/.env without overriding variables already set.
func TestMain(m *testing.M) {
	_ = godotenv.Load("../.env")
	os.Exit(m.Run())
}
