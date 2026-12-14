// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/cloud-ru/evo-cmcp/internal/config"
	"github.com/cloud-ru/evo-cmcp/internal/engine"
)

const (
	devProject = "11111111-1111-1111-1111-111111111111"
	devID      = "22222222-2222-2222-2222-222222222222"
	devValue   = "marker-for-variable-value"
)

func devTestRegistry(t *testing.T) (*Registry, *http.Client) {
	t.Helper()
	t.Setenv("EVO_REPO_AUTH", "eds")
	t.Setenv("EVO_WORKFLOW_AUTH", "eds")
	t.Setenv("EDS_PROJECT_ID", devProject)
	t.Setenv("EDS_API_KEY", "test-only-eds-credential")
	reg := New(func(overrides map[string]any) (*engine.Engine, error) {
		if len(overrides) != 0 {
			t.Fatal("active project was overridden")
		}
		return &engine.Engine{Config: config.Config{ProjectID: devProject}}, nil
	})
	reg.SetStateDir(t.TempDir())
	client := edsHTTPClient()
	original := edsHTTP
	edsHTTP = client
	t.Cleanup(func() { edsHTTP = original })
	return reg, client
}

func TestDevServicesWritePreviewsAndOptIn(t *testing.T) {
	reg, client := devTestRegistry(t)
	client.Transport = edsTestTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("preview or invalid request reached API: %s", req.Method)
		return nil, nil
	})
	t.Setenv("EVO_DEVSERVICES_WRITE", "1")
	for _, op := range devServicesOps {
		if op.method == http.MethodGet {
			continue
		}
		t.Run(op.name, func(t *testing.T) {
			tool, ok := reg.Lookup(op.name)
			if !ok || !tool.Mutating || !AlwaysNeedsConsent(tool) {
				t.Fatal("expected a gated mutating tool")
			}
			args := make(map[string]any)
			for _, key := range op.required {
				args[key] = map[string]string{"name": "demo", "value": devValue, "repository_id": devID, "branch": "main"}[key]
			}
			if op.pathID != "" {
				args[op.pathID] = devID
			}
			answer, failed := tool.Handler(t.Context(), args)
			if !failed || !strings.Contains(answer, "confirmation_required") ||
				!strings.Contains(answer, devProject) || strings.Contains(answer, devValue) {
				t.Fatalf("unexpected preview: %s", answer)
			}
			if op.name == "workflow_app_create" && !strings.Contains(answer, "first deployment") {
				t.Fatal("missing automatic deployment impact")
			}
		})
	}
	tool, _ := reg.Lookup("repo_delete")
	for _, args := range []map[string]any{
		{"confirmed": true},
		{"id": devID, "confirmed": true, "project_id": devID},
	} {
		if answer, failed := tool.Handler(t.Context(), args); !failed || !strings.Contains(answer, "USAGE") {
			t.Fatalf("invalid arguments accepted: %s", answer)
		}
	}
	t.Setenv("EVO_DEVSERVICES_WRITE", "")
	if answer, failed := tool.Handler(t.Context(), map[string]any{"id": devID, "confirmed": true}); !failed ||
		!strings.Contains(answer, "EVO_DEVSERVICES_WRITE=1") {
		t.Fatalf("disabled write was accepted: %s", answer)
	}
}

func TestDevServicesOperationRequests(t *testing.T) {
	reg, client := devTestRegistry(t)
	t.Setenv("EVO_DEVSERVICES_WRITE", "1")
	for _, test := range []struct {
		name, method, route, body, reply, want string
		args                                   map[string]any
		status                                 int
	}{
		{"repo_create", "POST", "/repo/api/v1/project/" + devProject + "/repository", `{"name":"demo","project_id":"` + devProject + `","type":"git","visibility_level":"private"}`, `{"id":"` + devID + `","clone":{"https":"hidden"}}`, devID, map[string]any{"name": "demo"}, 201},
		{"repo_delete", "DELETE", "/repo/api/v1/project/" + devProject + "/repository/" + devID, "", "", "ok", map[string]any{"id": devID}, 204},
		{"workflow_app_create", "POST", "/workflow/v1/project/" + devProject + "/application", `{"branch":"main","name":"demo","repository_id":"` + devID + `"}`, `{"id":"` + devID + `"}`, devID, map[string]any{"name": "demo", "branch": "main", "repository_id": devID}, 201},
		{"workflow_app_update", "PATCH", "/workflow/v1/project/" + devProject + "/application/" + devID, `{"branch":"main","port":8080}`, "", "ok", map[string]any{"id": devID, "branch": "main", "port": 8080}, 204},
		{"workflow_app_deploy", "POST", "/workflow/v1/project/" + devProject + "/application/" + devID + "/deployment", `{}`, "", "ok", map[string]any{"id": devID}, 202},
		{"workflow_space_list", "GET", "/workflow/v1/project/" + devProject + "/space/list?limit=50&offset=0", "", `{"application_spaces":[{"id":"` + devID + `","name":"demo","payload":"hidden"}],"total":1}`, "application_spaces", nil, 200},
		{"workflow_pipeline_run", "POST", "/workflow/v1/project/" + devProject + "/pipeline/" + devID + "/run?branch=release%2Ftest", "", `{"run_id":"` + devID + `","config":"hidden"}`, "run_id", map[string]any{"pipeline_id": devID, "branch": "release/test"}, 200},
		{"workflow_variable_update", "PUT", "/workflow/v1/project/" + devProject + "/pipeline/" + devID + "/variable?name=A%26B", `{"value":"` + devValue + `"}`, `{"value":"` + devValue + `"}`, "ok", map[string]any{"pipeline_id": devID, "name": "A&B", "value": devValue}, 200},
		{"workflow_variable_list", "GET", "/workflow/v1/project/" + devProject + "/pipeline/" + devID + "/variable/list", "", `{"variables":[{"name":"demo","value":"` + devValue + `"}]}`, "demo", map[string]any{"pipeline_id": devID}, 200},
		{"workflow_job_list", "GET", "/workflow/v1/project/" + devProject + "/job/list?limit=50&offset=0&run_id=" + devID, "", `{"jobs":[{"id":"` + devID + `","status":"done","config":"hidden"}]}`, "jobs", map[string]any{"run_id": devID}, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			client.Transport = edsTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method == "GET" && test.name == "workflow_app_create" {
					if req.URL.Path != "/repo/api/v1/project/"+devProject+"/repository/"+devID {
						t.Errorf("unexpected repository preflight: %s", req.URL.Path)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"` + devID + `"}`))}, nil
				}
				requests++
				if req.Method != test.method || req.URL.Host != "devtools.api.cloud.ru" || req.URL.RequestURI() != test.route {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL)
				}
				body := ""
				if req.Body != nil {
					bytes, err := io.ReadAll(req.Body)
					if err != nil {
						t.Fatal(err)
					}
					body = string(bytes)
				}
				if body != test.body {
					t.Error("request body does not match documented contract")
				}
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.reply))}, nil
			})
			args := make(map[string]any)
			maps.Copy(args, test.args)
			if test.method != "GET" {
				args["confirmed"] = true
			}
			tool, _ := reg.Lookup(test.name)
			answer, failed := tool.Handler(t.Context(), args)
			if requests != 1 || failed || !strings.Contains(answer, test.want) ||
				strings.Contains(answer, "hidden") || strings.Contains(answer, devValue) {
				t.Fatalf("unexpected response (requests=%d): %s", requests, answer)
			}
		})
	}
}
