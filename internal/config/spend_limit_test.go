package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectSpendLimitConfig(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		usd       float64 // 0 is no limit
		stops     bool
		bad       bool
	}{
		{"unset", `{}`, 0, false, false},
		{"only an amount", `{"spendLimit":{"monthlyUsd":12.5}}`, 12.5, false, false},
		{"warn", `{"spendLimit":{"monthlyUsd":5,"atLimit":"warn"}}`, 5, false, false},
		{"stop", `{"spendLimit":{"monthlyUsd":5,"atLimit":" Stop "}}`, 5, true, false},
		{"no amount", `{"spendLimit":{"atLimit":"stop"}}`, 0, false, false},
		// Nothing and a limit of nothing are different, and the second helps nobody.
		{"zero", `{"spendLimit":{"monthlyUsd":0}}`, 0, false, true},
		{"negative", `{"spendLimit":{"monthlyUsd":-1}}`, 0, false, true},
		{"typo", `{"spendLimit":{"monthlyUsd":5,"atLimit":"halt"}}`, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m ProjectsMap
			err := json.Unmarshal([]byte(`{"app":`+strings.Replace(tc.raw, "{", `{"path":"/x"`+map[bool]string{true: ",", false: ""}[tc.raw != "{}"], 1)+`}`), &m)
			if (err != nil) != tc.bad {
				t.Fatalf("err=%v", err)
			}
			if tc.bad {
				return
			}
			// What a save writes means the same.
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			limit, ok := (&Config{Projects: cloneProjectsMap(m)}).ProjectSpendLimit("app")
			if ok != (tc.usd > 0) || limit.Stops() != tc.stops || ok && *limit.MonthlyUSD != tc.usd {
				t.Fatalf("limit=%+v ok=%v", limit, ok)
			}
		})
	}
}
