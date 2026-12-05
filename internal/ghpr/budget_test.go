package ghpr

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestReadGraphQLBudget(t *testing.T) {
	reset := time.Date(2026, 12, 5, 5, 6, 50, 0, time.UTC)
	raw := []byte(`{"data":{"rateLimit":{"remaining":2755,"resetAt":"2026-12-05T05:06:50Z"}}}`)
	rem, got, err := ReadGraphQLBudget(t.Context(), func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "api graphql") || !strings.Contains(joined, "rateLimit") {
			t.Fatalf("query: %s %s", name, joined)
		}
		return raw, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rem != 2755 {
		t.Fatalf("remaining=%d", rem)
	}
	if !got.Equal(reset) {
		t.Fatalf("reset=%s", got)
	}
}

func TestReadGraphQLBudgetRateLimit(t *testing.T) {
	_, _, err := ReadGraphQLBudget(t.Context(), func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		return []byte(`{"errors":[{"message":"API rate limit already exceeded for user ID 1"}]}`), nil
	})
	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("err=%v", err)
	}
}
