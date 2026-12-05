package ghpr

import (
	"context"
	jsonv2 "encoding/json/v2"
	"fmt"
	"time"
)

// GraphQL budget query. One point. The poller reads it before spending the
// rest of a cycle so reviews, update-branch, and page loads still have
// points when the hour runs low. Merging a pull request uses the REST core
// bucket and does not draw on this.
const graphQLBudgetQuery = "query { rateLimit { remaining resetAt } }"

// ReadGraphQLBudget returns the authenticated user's remaining GraphQL points
// and when that window resets.
func ReadGraphQLBudget(ctx context.Context, run Runner) (remaining int, reset time.Time, err error) {
	if run == nil {
		run = defaultRunner
	}
	raw, err := run(ctx, "", "gh", "api", "graphql", "-f", "query="+graphQLBudgetQuery)
	if err != nil {
		return 0, time.Time{}, err
	}
	var env struct {
		Data struct {
			RateLimit struct {
				Remaining int       `json:"remaining"`
				ResetAt   time.Time `json:"resetAt"`
			} `json:"rateLimit"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := jsonv2.Unmarshal(raw, &env); err != nil {
		return 0, time.Time{}, fmt.Errorf("graphql budget json: %w", err)
	}
	if len(env.Errors) > 0 {
		return 0, time.Time{}, fmt.Errorf("graphql: %s", env.Errors[0].Message)
	}
	return env.Data.RateLimit.Remaining, env.Data.RateLimit.ResetAt, nil
}
