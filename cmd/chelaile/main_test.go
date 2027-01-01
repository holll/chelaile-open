package main

import (
	"strings"
	"testing"

	"github.com/holll/chelaile-open/internal/gateway"
)

func TestConfigureDataSource(t *testing.T) {
	sourceEnv := []string{
		"CHELAILE_DATA_URL", "CHELAILE_DATA_TOKEN", "CHELAILE_DATA_MODE",
		"CHELAILE_BASE_URL", "CHELAILE_API_BASE_URL",
	}
	for _, tc := range []struct {
		name, wantMode, wantErr string
		env                     map[string]string
	}{
		{name: "default is chelaile", wantMode: gateway.DataModeChelaile},
		{
			name: "explicit chelaile with local upstream", wantMode: gateway.DataModeChelaile,
			env: map[string]string{
				"CHELAILE_DATA_MODE": "chelaile", "CHELAILE_BASE_URL": "http://127.0.0.1:9911",
				"CHELAILE_API_BASE_URL": "http://127.0.0.1:9912",
			},
		},
		{
			name: "authorized via data URL", wantMode: gateway.DataModeAuthorized,
			env: map[string]string{"CHELAILE_DATA_URL": "https://data.example.test"},
		},
		{name: "demo removed", wantErr: "已移除", env: map[string]string{"CHELAILE_DATA_MODE": "demo"}},
		{name: "authorized needs URL", wantErr: "CHELAILE_DATA_URL", env: map[string]string{"CHELAILE_DATA_MODE": "authorized"}},
		{
			name: "data URL conflicts with chelaile mode", wantErr: "冲突",
			env: map[string]string{"CHELAILE_DATA_URL": "https://data.example.test", "CHELAILE_DATA_MODE": "chelaile"},
		},
		{
			name: "data URL conflicts with base URL", wantErr: "仅可用于",
			env: map[string]string{"CHELAILE_DATA_URL": "https://data.example.test", "CHELAILE_BASE_URL": "https://web.example.test"},
		},
		{name: "token needs URL", wantErr: "CHELAILE_DATA_URL", env: map[string]string{"CHELAILE_DATA_TOKEN": "secret"}},
		{name: "unknown mode", wantErr: "未知", env: map[string]string{"CHELAILE_DATA_MODE": "bogus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range sourceEnv {
				t.Setenv(key, "")
			}
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			cfg := gateway.Config{}
			err := configureDataSource(&cfg)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("configureDataSource() error = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("configureDataSource() error = %v", err)
			}
			if cfg.DataMode != tc.wantMode || cfg.Source == nil {
				t.Fatalf("cfg = mode %q, source %T; want mode %q and a source", cfg.DataMode, cfg.Source, tc.wantMode)
			}
		})
	}
}
