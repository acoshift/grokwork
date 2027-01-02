package main

import (
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

func TestRegisterDiscord(t *testing.T) {
	for _, token := range []string{"", "tok"} {
		cfg := &config.Config{DiscordToken: token, Channels: map[string]string{"c": "app"}}
		b := bot.New(cfg, nil, nil)
		dg, err := registerDiscord(cfg, b)
		if err != nil {
			t.Fatal(err)
		}
		if on := token != ""; (dg != nil) != on || b.DiscordReady() != on || b.Discord() != dg {
			t.Errorf("token %q: session=%v ready=%v", token, dg != nil, b.DiscordReady())
		}
	}
}
