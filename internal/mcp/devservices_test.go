// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDevServicesCatalogMatchesConfiguration(t *testing.T) {
	for _, test := range []struct {
		name, auth, write  string
		readOnly           bool
		wantEDS, wantWrite bool
	}{
		{"iam", "iam", "", false, false, false},
		{"iam_write", "iam", "1", false, false, true},
		{"eds_no_write", "eds", "", false, true, false},
		{"eds_write", "eds", "1", false, true, true},
		{"read_only", "eds", "1", true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("EVO_WORKFLOW_AUTH", test.auth)
			t.Setenv("EVO_DEVSERVICES_WRITE", test.write)
			srv := New(nil, "test")
			if err := srv.SetToolsets([]string{"repo", "workflow"}); err != nil {
				t.Fatal(err)
			}
			if test.readOnly {
				srv.SetReadOnly()
			}
			served := map[string]bool{}
			for _, tool := range srv.ListTools() {
				served[tool.Name] = true
			}
			for _, name := range []string{"repo_list", "workflow_app_list", "workflow_run_get"} {
				if !served[name] {
					t.Errorf("%s must remain advertised in %s", name, test.name)
				}
			}
			for _, name := range []string{"workflow_run_list", "workflow_pipeline_list", "workflow_space_list", "workflow_variable_list", "workflow_job_list"} {
				if served[name] != test.wantEDS {
					t.Errorf("%s catalogue mismatch", name)
				}
			}
			for _, name := range []string{"repo_create", "workflow_app_create"} {
				if served[name] != test.wantWrite {
					t.Errorf("%s write catalogue mismatch", name)
				}
			}
			if served["workflow_variable_update"] != (test.wantEDS && test.wantWrite) {
				t.Error("EDS-only write catalogue mismatch")
			}
			for _, denied := range []struct{ tool, reason string }{
				{"workflow_space_list", "EVO_WORKFLOW_AUTH=eds"},
				{"repo_create", "EVO_DEVSERVICES_WRITE=1"},
			} {
				if served[denied.tool] || (denied.tool == "repo_create" && test.readOnly) {
					continue
				}
				params, _ := json.Marshal(map[string]any{"name": denied.tool, "arguments": map[string]any{"confirmed": true}})
				answer := srv.handleToolCall(t.Context(), &rpcRequest{Params: params})
				if answer.Error == nil || answer.Error.Code != codeInvalidParams || !strings.Contains(answer.Error.Message, denied.reason) {
					t.Errorf("direct call to %s was not refused with the configuration hint", denied.tool)
				}
			}
		})
	}
}
