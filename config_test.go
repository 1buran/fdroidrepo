package main

import (
	"strings"
	"testing"
)

func TestPublishConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     publishConfig
		wantErr string
	}{
		{
			name: "private repository",
			cfg:  publishConfig{basicUser: "ghost", basicPass: "reader-password", adminToken: "admin-token"},
		},
		{
			name: "public repository",
			cfg:  publishConfig{adminToken: "admin-token"},
		},
		{
			name:    "only one reader credential",
			cfg:     publishConfig{basicUser: "ghost", adminToken: "admin-token"},
			wantErr: "BASIC_USER and BASIC_PASS",
		},
		{
			name:    "missing admin token",
			cfg:     publishConfig{},
			wantErr: "ADMIN_TOKEN",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validate failed: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validate returned %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
}
