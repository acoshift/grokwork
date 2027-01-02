package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Any other change of the settings must not turn notifications on again.
func TestWebPushSurvivesASave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c := &Config{ConfigPath: path}
	if !c.WebPushEnabled() {
		t.Fatal("not on by default")
	}
	c.WebPush = new(false)
	if err := c.saveLocked(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"webPush": false`) || c.WebPushEnabled() {
		t.Fatalf("err=%v saved=%s", err, raw)
	}
}
