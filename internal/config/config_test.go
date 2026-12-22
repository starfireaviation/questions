package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.AdminAddr != "127.0.0.1:8081" || cfg.RefreshInterval != 30*time.Second || cfg.Model != "claude-opus-5-6" {
		t.Errorf("defaults: %+v", cfg)
	}
	bad := map[string]string{"REFRESH_INTERVAL": "5ms", "LOG_LEVEL": "loud", "LOG_FORMAT": "xml", "EFFORT": "huge"}
	_, err = Load(func(k string) string { return bad[k] })
	for k := range bad {
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("no error about %s: %v", k, err)
		}
	}
}
