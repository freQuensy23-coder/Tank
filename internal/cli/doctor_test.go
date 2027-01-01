package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func TestDoctorChecksTheSignInThatTheGatewayUses(t *testing.T) {
	present := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(present, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := present + ".missing"
	for name, tc := range map[string]struct {
		url, key, file, check, absent string
		ok                            bool
	}{
		"broker without the file": {"https://broker.invalid/v1/responses", "FAKE-key", missing, "codex_upstream_key", "codex_auth_file_present", true},
		"broker without a key":    {"https://broker.invalid/v1/responses", "", present, "codex_upstream_key", "codex_auth_file_present", false},
		"own sign-in":             {"", "", present, "codex_auth_file_present", "codex_upstream_key", true},
		"own sign-in missing":     {"", "FAKE-key", missing, "codex_auth_file_present", "codex_upstream_key", false},
	} {
		t.Run(name, func(t *testing.T) {
			gen, err := config.NewTestGeneration(config.Settings{
				CodexUpstreamURL: tc.url, CodexUpstreamKey: config.Secret(tc.key), CodexAuthPath: tc.file,
			}, nil, "test", "test")
			if err != nil {
				t.Fatal(err)
			}
			d := &diagnosis{ready: true}
			d.settings(&app.App{Gen: gen})
			seen := map[string]bool{}
			for _, one := range d.checks {
				row := one.(record.Object)
				check, _ := row.Get("check")
				ok, _ := row.Get("ok")
				seen[check.(string)] = ok.(bool)
			}
			if ok, found := seen[tc.check]; !found || ok != tc.ok {
				t.Errorf("%s: found %t, ok %t", tc.check, found, ok)
			}
			if _, found := seen[tc.absent]; found {
				t.Errorf("%s is checked too", tc.absent)
			}
		})
	}
}

func TestDoctorChecksXListOrApifyCredentials(t *testing.T) {
	for name, tc := range map[string]struct {
		settings config.Settings
		want     map[string]bool
		absent   []string
	}{
		"x list configured": {
			settings: config.Settings{XListID: "12345", XAuthToken: "FAKE-auth", XCSRFToken: "FAKE-ct0"},
			want:     map[string]bool{"x_list_id": true, "x_auth_token": true, "x_ct0": true},
			absent:   []string{"apify_api_token"},
		},
		"x list missing ct0": {
			settings: config.Settings{XListID: "12345", XAuthToken: "FAKE-auth"},
			want:     map[string]bool{"x_list_id": true, "x_auth_token": true, "x_ct0": false},
			absent:   []string{"apify_api_token"},
		},
		"apify fallback": {
			settings: config.Settings{ApifyAPIToken: "FAKE-apify"},
			want:     map[string]bool{"apify_api_token": true},
			absent:   []string{"x_list_id", "x_auth_token", "x_ct0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			gen, err := config.NewTestGeneration(tc.settings, nil, "test", "test")
			if err != nil {
				t.Fatal(err)
			}
			d := &diagnosis{ready: true}
			d.settings(&app.App{Gen: gen})
			seen := map[string]bool{}
			for _, one := range d.checks {
				row := one.(record.Object)
				check, _ := row.Get("check")
				ok, _ := row.Get("ok")
				seen[check.(string)] = ok.(bool)
			}
			for key, wantOK := range tc.want {
				if gotOK, found := seen[key]; !found || gotOK != wantOK {
					t.Errorf("%s: found %t, ok %t, want %t", key, found, gotOK, wantOK)
				}
			}
			for _, key := range tc.absent {
				if _, found := seen[key]; found {
					t.Errorf("%s should not be checked", key)
				}
			}
		})
	}
}
