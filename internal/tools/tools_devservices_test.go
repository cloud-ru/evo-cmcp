// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cloud-ru/evo-cmcp/internal/auth"
	"github.com/cloud-ru/evo-cmcp/internal/config"
	"github.com/cloud-ru/evo-cmcp/internal/engine"
)

type edsTestTransport func(*http.Request) (*http.Response, error)

func (f edsTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type devServicesTokenProvider func(context.Context) (auth.Token, error)

func (p devServicesTokenProvider) Token(ctx context.Context) (auth.Token, error) { return p(ctx) }

func TestDevServicesReads(t *testing.T) {
	const project = "11111111-1111-1111-1111-111111111111"
	const id = "22222222-2222-2222-2222-222222222222"
	const key = "test-only-eds-credential"
	t.Setenv("EVO_REPO_AUTH", "eds")
	t.Setenv("EVO_WORKFLOW_AUTH", "eds")
	t.Setenv("EDS_PROJECT_ID", project)
	t.Setenv("EDS_API_KEY", key)
	reg := New(func(overrides map[string]any) (*engine.Engine, error) {
		if len(overrides) != 0 {
			t.Fatal("tool overrode the active project")
		}
		return &engine.Engine{Config: config.Config{ProjectID: project}}, nil
	})
	reg.SetStateDir(t.TempDir())
	client := edsHTTPClient()
	original := edsHTTP
	edsHTTP = client
	t.Cleanup(func() { edsHTTP = original })
	const metadata = `{"id":"` + id + `","name":"demo","status":"running","clone":{"https":"https://user:secret@example.test/repo"},"snapshot":"private data","repository_url":"https://user:secret@example.test/repo"}`
	for _, test := range []struct {
		name, endpoint, query, body, field string
		args                               map[string]any
	}{
		{"repo_list", "/repo/api/v1/project/" + project + "/repositories", "limit=7&offset=0&search=a%26b&sort=updated_at_desc&type=git", `{"repositories":[` + metadata + `]}`, "repositories", map[string]any{"limit": 7, "search": "a&b"}},
		{"repo_get", "/repo/api/v1/project/" + project + "/repository/" + id, "", metadata, "id", map[string]any{"id": id}},
		{"workflow_app_list", "/workflow/v1/project/" + project + "/application/list", "limit=50&offset=0&sort=created_at_desc&space_id=" + id, `{"applications":[` + metadata + `]}`, "applications", map[string]any{"space_id": id}},
		{"workflow_app_get", "/workflow/v1/project/" + project + "/application/" + id, "", metadata, "id", map[string]any{"id": id}},
		{"workflow_run_list", "/workflow/v1/project/" + project + "/run/list", "limit=50&offset=0&pipeline_id=" + id + "&with_config=false", `{"runs":[` + metadata + `]}`, "runs", map[string]any{"pipeline_id": id}},
		{"workflow_run_get", "/workflow/v1/project/" + project + "/run/" + id, "", metadata, "id", map[string]any{"id": id}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			client.Transport = edsTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != "devtools.api.cloud.ru" ||
					req.URL.Path != test.endpoint || req.URL.RawQuery != test.query || req.Header.Get("X-API-KEY") != key {
					t.Errorf("unexpected EDS request: %s %s", req.Method, req.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			tool, ok := reg.Lookup(test.name)
			if !ok || tool.Mutating || AlwaysNeedsConsent(tool) {
				t.Fatalf("expected a read-only tool: %s", test.name)
			}
			answer, failed := tool.Handler(t.Context(), test.args)
			var result struct {
				Untrusted []string `json:"_untrusted"`
			}
			if failed || calls != 1 || strings.Contains(answer, "secret") || strings.Contains(answer, "private data") ||
				json.Unmarshal([]byte(answer), &result) != nil ||
				!strings.Contains(strings.Join(result.Untrusted, ","), test.field) {
				t.Fatalf("unexpected tool response: %s (calls=%d)", answer, calls)
			}
		})
	}

	tool, _ := reg.Lookup("repo_get")
	client.Transport = edsTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid arguments or project reached EDS")
		return nil, nil
	})
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": "../admin"}); !failed || !strings.Contains(answer, "USAGE") {
		t.Fatalf("invalid repository ID was accepted: %s", answer)
	}
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": id, "project_id": id}); !failed || !strings.Contains(answer, "USAGE") {
		t.Fatalf("project override was accepted: %s", answer)
	}
	t.Setenv("EDS_PROJECT_ID", id)
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": id}); !failed || !strings.Contains(answer, "CONFIG_INVALID") {
		t.Fatalf("mismatched project was accepted: %s", answer)
	}
	t.Setenv("EDS_PROJECT_ID", project)
	t.Setenv("EDS_API_KEY", "")
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": id}); !failed || !strings.Contains(answer, "AUTH_REQUIRED") {
		t.Fatalf("missing credentials were accepted: %s", answer)
	}
	t.Setenv("EDS_API_KEY", key)
	client.Transport = edsTestTransport(func(*http.Request) (*http.Response, error) {
		body := `{"id":"` + id + `","name":"reflected ` + key + `"}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": id}); !failed || strings.Contains(answer, key) {
		t.Fatalf("credential-bearing metadata was accepted: %s", answer)
	}
}

func TestDevServicesIAMMode(t *testing.T) {
	const project = "11111111-1111-1111-1111-111111111111"
	const id = "22222222-2222-2222-2222-222222222222"
	const token = "test-only-iam-token"
	t.Setenv("EVO_REPO_AUTH", "")
	t.Setenv("EVO_WORKFLOW_AUTH", "")
	t.Setenv("EDS_PROJECT_ID", project)
	t.Setenv("EDS_API_KEY", "test-only-eds-credential")

	tokenCalls := 0
	reg := New(func(overrides map[string]any) (*engine.Engine, error) {
		return &engine.Engine{
			Config: config.Config{ProjectID: project},
			Auth: devServicesTokenProvider(func(context.Context) (auth.Token, error) {
				tokenCalls++
				return auth.Token{Value: token}, nil
			}),
		}, nil
	})
	reg.SetStateDir(t.TempDir())
	client := edsHTTPClient()
	original := edsHTTP
	edsHTTP = client
	t.Cleanup(func() { edsHTTP = original })

	for _, test := range []struct {
		name, host, path, body string
		args                   map[string]any
		status                 int
		wantReason             string
	}{
		{"repo_list", "devtools.api.cloud.ru", "/repo/api/v1/project/" + project + "/repositories", `{}`, nil, http.StatusForbidden, "AUTH_FAILED"},
		{"repo_get", "devtools.api.cloud.ru", "/repo/api/v1/project/" + project + "/repository/" + id, `{"id":"demo"}`, map[string]any{"id": id}, http.StatusOK, ""},
		{"workflow_app_list", "pipeline.cloud.ru", "/public-api/v1/project/" + project + "/application/list", `{"applications":[]}`, nil, http.StatusOK, ""},
		{"workflow_app_get", "pipeline.cloud.ru", "/public-api/v1/project/" + project + "/application/" + id, `{"id":"demo"}`, map[string]any{"id": id}, http.StatusOK, ""},
		{"workflow_run_get", "pipeline.cloud.ru", "/public-api/v1/project/" + project + "/run/" + id, `{"id":"` + token + `"}`, map[string]any{"id": id}, http.StatusOK, "API_ERROR"},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := tokenCalls
			requests := 0
			client.Transport = edsTestTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.Host != test.host || req.URL.Path != test.path ||
					req.Header.Get("Authorization") != "Bearer "+token || req.Header.Get("X-API-KEY") != "" {
					t.Errorf("unexpected IAM request: %s %s", req.Method, req.URL)
				}
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			tool, _ := reg.Lookup(test.name)
			answer, failed := tool.Handler(t.Context(), test.args)
			if requests != 1 || tokenCalls != before+1 || failed != (test.wantReason != "") ||
				!strings.Contains(answer, test.wantReason) || strings.Contains(answer, token) {
				t.Fatalf("unexpected IAM result (requests=%d, failed=%t)", requests, failed)
			}
		})
	}
	client.Transport = edsTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unsupported or invalid IAM configuration reached the API")
		return nil, nil
	})
	before := tokenCalls
	tool, _ := reg.Lookup("workflow_run_list")
	if answer, failed := tool.Handler(t.Context(), nil); !failed || !strings.Contains(answer, "CONFIG_INVALID") || tokenCalls != before {
		t.Fatalf("unsupported IAM route was accepted")
	}
	t.Setenv("EVO_WORKFLOW_AUTH", "invalid")
	tool, _ = reg.Lookup("workflow_app_list")
	if answer, failed := tool.Handler(t.Context(), nil); !failed || !strings.Contains(answer, "CONFIG_INVALID") || tokenCalls != before {
		t.Fatalf("invalid IAM auth mode was accepted")
	}
}

func TestDevServicesHTTPRefusals(t *testing.T) {
	const value = "test-only-secret-in-upstream-error"
	for _, test := range []struct {
		name   string
		status int
		body   string
		reason string
	}{
		{"redirect", http.StatusFound, value, "API_ERROR"},
		{"authorization", http.StatusForbidden, value, "AUTH_FAILED"},
		{"not_found", http.StatusNotFound, value, "NOT_FOUND"},
		{"rate_limit", http.StatusTooManyRequests, value, "API_RATE_LIMITED"},
		{"invalid_json", http.StatusOK, value, "API_ERROR"},
		{"oversized", http.StatusOK, `{}` + strings.Repeat(" ", edsMaxResponse), "API_ERROR"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := edsHTTPClient()
			calls := 0
			client.Transport = edsTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{
					StatusCode: test.status,
					Header:     http.Header{"Location": {"https://other.example.test/"}},
					Body:       io.NopCloser(strings.NewReader(test.body)),
				}, nil
			})
			var out edsRepository
			err := edsGet(t.Context(), client, repoProjectURL, devServicesAccess{secret: "test-only-key"}, &out)
			if calls != 1 || err == nil || !strings.Contains(errResult(err), test.reason) || strings.Contains(errResult(err), value) {
				t.Fatalf("unexpected response: %v (requests=%d)", err, calls)
			}
		})
	}
}
