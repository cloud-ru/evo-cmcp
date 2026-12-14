// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/cloud-ru/evo-cmcp/internal/engine"
	clierrors "github.com/cloud-ru/evo-cmcp/internal/errors"
	"github.com/cloud-ru/evo-cmcp/internal/i18n"
)

// Each operation names a documented project-relative route, with at most
// one UUID path component. Requests and responses have explicit field lists.
type devServicesOp struct {
	name, ru, description string
	api                   devServicesAPI
	method, path, pathID  string
	props                 map[string]any
	required, query, body []string
	page                  bool
	list                  string
	fields                fieldSet
	impact                string
	destructive           bool
}

var (
	devPageFields = fieldSet{"id": nil, "name": nil, "description": nil, "status": nil, "created_at": nil, "updated_at": nil}
	devAppFields  = fieldSet{"id": nil, "name": nil, "status": nil, "branch": nil, "repository_id": nil, "pipeline_id": nil, "run_id": nil, "port": nil, "space_id": nil}
	devRepoFields = fieldSet{"id": nil, "name": nil, "description": nil, "type": nil, "visibility_level": nil}
	devRunFields  = fieldSet{"id": nil, "run_id": nil, "pipeline_id": nil, "status": nil, "branch": nil}
	devJobFields  = fieldSet{"id": nil, "name": nil, "run_id": nil, "status": nil, "created_at": nil, "updated_at": nil, "started_at": nil, "finished_at": nil}
	devVarFields  = fieldSet{"name": nil}
)

func devText(description string) map[string]any {
	return withMinLength(strProp(description))
}

var devServicesOps = []devServicesOp{
	{
		name: "repo_create", ru: "Создать Git-репозиторий", description: "Create a Git repository in the active project.",
		api: repoAPI, method: http.MethodPost, path: "/repository",
		props: map[string]any{
			"name": devText("Repository name."), "description": strProp("Repository description."),
			"visibility_level": enumProp("Repository visibility. Default: private.", "private", "shadow"),
		},
		required: []string{"name"}, body: []string{"name", "description", "visibility_level"}, fields: devRepoFields,
	},
	{
		name: "repo_delete", ru: "Удалить Git-репозиторий", description: "Permanently delete a Git repository by UUID.",
		api: repoAPI, method: http.MethodDelete, path: "/repository/%s", pathID: "id",
		impact: "Permanently deletes the repository and its contents.", destructive: true,
	},
	{
		name: "workflow_app_create", ru: "Создать приложение Workflow Studio", description: "Create an application from a Repo repository in the active project. Starts its first deployment automatically.",
		api: workflowAPI, method: http.MethodPost, path: "/application",
		props: map[string]any{
			"name": devText("Application name."), "branch": devText("Git branch."),
			"repository_id": uuidProp("Repository UUID from repo_list."), "space_id": uuidProp("Optional application-space UUID."),
			"port": inRange(1, 65535, intProp("Application port.")),
		},
		required: []string{"name", "branch", "repository_id"}, body: []string{"name", "branch", "repository_id", "space_id", "port"},
		fields: devAppFields, impact: "Creating this application triggers its first deployment.",
	},
	{
		name: "workflow_app_update", ru: "Изменить приложение Workflow Studio", description: "Update a Workflow Studio application's branch, name, space or port.",
		api: workflowAPI, method: http.MethodPatch, path: "/application/%s", pathID: "id",
		props: map[string]any{
			"name": devText("New application name."), "branch": devText("Git branch. Supply the current branch when changing other fields."),
			"space_id": uuidProp("Optional new application-space UUID."), "port": inRange(1, 65535, intProp("New application port.")),
		},
		required: []string{"branch"}, body: []string{"name", "branch", "space_id", "port"}, fields: devAppFields,
		impact: "Changes the application's deployment settings.",
	},
	{
		name: "workflow_app_delete", ru: "Удалить приложение Workflow Studio", description: "Delete a Workflow Studio application by UUID.",
		api: workflowAPI, method: http.MethodDelete, path: "/application/%s", pathID: "id",
		impact: "Deletes the application and can remove its live publication.", destructive: true,
	},
	{
		name: "workflow_app_deploy", ru: "Опубликовать приложение Workflow Studio", description: "Start deployment and publication of a Workflow Studio application.",
		api: workflowAPI, method: http.MethodPost, path: "/application/%s/deployment", pathID: "id",
		body: []string{}, fields: devRunFields, impact: "Starts a deployment that can change the live publication.",
	},
	{
		name: "workflow_app_deployments", ru: "Список развёртываний приложения", description: "List deployment metadata for a Workflow Studio application.",
		api: workflowAPI, method: http.MethodGet, path: "/application/%s/deployment/list", pathID: "id",
		page: true, list: "deployments", fields: devRunFields,
	},
	{
		name: "workflow_space_list", ru: "Список пространств Workflow Studio", description: "List Workflow Studio application spaces (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/space/list", page: true, list: "application_spaces", fields: devPageFields,
	},
	{
		name: "workflow_space_get", ru: "Получить пространство Workflow Studio", description: "Read Workflow Studio application-space metadata (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/space/%s", pathID: "id", fields: devPageFields,
	},
	{
		name: "workflow_space_create", ru: "Создать пространство Workflow Studio", description: "Create a Workflow Studio application space (EDS mode).",
		api: workflowRunAPI, method: http.MethodPost, path: "/space", props: map[string]any{"name": devText("Space name.")},
		required: []string{"name"}, body: []string{"name"}, fields: devPageFields,
	},
	{
		name: "workflow_space_update", ru: "Переименовать пространство Workflow Studio", description: "Rename a Workflow Studio application space (EDS mode).",
		api: workflowRunAPI, method: http.MethodPatch, path: "/space/%s", pathID: "id", props: map[string]any{"name": devText("New space name.")},
		required: []string{"name"}, body: []string{"name"}, fields: devPageFields,
	},
	{
		name: "workflow_space_delete", ru: "Удалить пространство Workflow Studio", description: "Delete a Workflow Studio application space (EDS mode).",
		api: workflowRunAPI, method: http.MethodDelete, path: "/space/%s", pathID: "id",
		impact: "Deletes the application space.", destructive: true,
	},
	{
		name: "workflow_pipeline_list", ru: "Список пайплайнов Workflow Studio", description: "List pipeline metadata (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/pipeline/list", page: true, list: "pipelines", fields: devPageFields,
	},
	{
		name: "workflow_pipeline_get", ru: "Получить пайплайн Workflow Studio", description: "Read pipeline metadata (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/pipeline/%s", pathID: "id", fields: devPageFields,
	},
	{
		name: "workflow_pipeline_run", ru: "Запустить пайплайн Workflow Studio", description: "Start a Workflow Studio pipeline on the given branch.",
		api: workflowAPI, method: http.MethodPost, path: "/pipeline/%s/run", pathID: "pipeline_id",
		props: map[string]any{"branch": devText("Git branch.")}, required: []string{"branch"}, query: []string{"branch"},
		fields: devRunFields, impact: "Starts a run. Pipeline actions can deploy or change cloud resources.",
	},
	{
		name: "workflow_run_stop", ru: "Остановить запуск Workflow Studio", description: "Stop a Workflow Studio pipeline run.",
		api: workflowAPI, method: http.MethodPost, path: "/run/%s/stop", pathID: "id",
		impact: "Interrupts the running pipeline.", destructive: true,
	},
	{
		name: "workflow_variable_list", ru: "Имена переменных пайплайна", description: "List pipeline variable names only (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/pipeline/%s/variable/list", pathID: "pipeline_id", list: "variables", fields: devVarFields,
	},
	{
		name: "workflow_variable_create", ru: "Создать переменную пайплайна", description: "Create a non-secret pipeline variable (EDS mode). Values do not appear in previews or results.",
		api: workflowRunAPI, method: http.MethodPost, path: "/pipeline/%s/variable", pathID: "pipeline_id",
		props:    map[string]any{"name": devText("Variable name."), "value": strProp("Non-secret value.")},
		required: []string{"name", "value"}, body: []string{"name", "value"},
	},
	{
		name: "workflow_variable_update", ru: "Изменить переменную пайплайна", description: "Replace the value of a non-secret pipeline variable (EDS mode).",
		api: workflowRunAPI, method: http.MethodPut, path: "/pipeline/%s/variable", pathID: "pipeline_id",
		props:    map[string]any{"name": devText("Variable name."), "value": strProp("Non-secret value.")},
		required: []string{"name", "value"}, query: []string{"name"}, body: []string{"value"}, destructive: true,
	},
	{
		name: "workflow_variable_delete", ru: "Удалить переменную пайплайна", description: "Delete a pipeline variable by name (EDS mode).",
		api: workflowRunAPI, method: http.MethodDelete, path: "/pipeline/%s/variable", pathID: "pipeline_id",
		props: map[string]any{"name": devText("Variable name.")}, required: []string{"name"}, query: []string{"name"}, destructive: true,
	},
	{
		name: "workflow_job_list", ru: "Список заданий запуска", description: "List Workflow Studio jobs for a run (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/job/list", props: map[string]any{"run_id": uuidProp("Run UUID.")},
		required: []string{"run_id"}, query: []string{"run_id"}, page: true, list: "jobs", fields: devJobFields,
	},
	{
		name: "workflow_job_get", ru: "Получить задание Workflow Studio", description: "Read Workflow Studio job metadata (EDS mode).",
		api: workflowRunAPI, method: http.MethodGet, path: "/job/%s", pathID: "id", fields: devJobFields,
	},
	{
		name: "workflow_job_stop", ru: "Остановить задание Workflow Studio", description: "Stop a running Workflow Studio job (EDS mode).",
		api: workflowRunAPI, method: http.MethodPost, path: "/job/%s/stop", pathID: "id",
		impact: "Interrupts the running job.", destructive: true,
	},
}

func declareDevServicesOps() {
	for _, op := range devServicesOps {
		group, verb, _ := strings.Cut(op.name, "_")
		cli := CLISpec{Group: group, Verb: strings.ReplaceAll(verb, "_", "-")}
		if op.pathID != "" {
			cli.Args = []string{op.pathID}
		}
		if _, hasValue := op.props["value"]; hasValue {
			cli.SecretFiles = map[string]bool{"value": true}
		}
		decls[op.name] = Decl{Project: true, Destructive: op.destructive, CLI: cli, WorkflowEDSOnly: op.api.iamBase == "",
			RU: toolRU{Short: op.ru}, Untrusted: untrustedAnswer{whole: true}}
	}
}

func (r *Registry) registerDevServicesOps() {
	for _, op := range devServicesOps {
		props := make(map[string]any, len(op.props)+3)
		maps.Copy(props, op.props)
		required := append([]string(nil), op.required...)
		if op.pathID != "" {
			props[op.pathID] = uuidProp("Resource UUID in the active project.")
			required = append(required, op.pathID)
		}
		if op.page {
			edsPageSchema(props)
		}
		if op.method != http.MethodGet {
			props["confirmed"] = confirmedProp()
			r.handlers[op.name] = r.gated(op.name, func(ctx context.Context, args map[string]any) (*Plan, error) {
				return r.planDevServicesOp(ctx, op, args)
			})
		} else {
			r.handlers[op.name] = func(ctx context.Context, args map[string]any) (string, bool) {
				return r.callDevServicesOp(ctx, op, args)
			}
		}
		r.tools = append(r.tools, Tool{Name: op.name, Description: op.description, InputSchema: objSchema(props, required...)})
	}
}

func (r *Registry) planDevServicesOp(ctx context.Context, op devServicesOp, args map[string]any) (*Plan, error) {
	if os.Getenv("EVO_DEVSERVICES_WRITE") != "1" {
		return nil, clierrors.New(clierrors.CodeUsage,
			i18n.T("DevServices writes are disabled", "Запись в DevServices отключена"),
			i18n.T("The operator must opt in with EVO_DEVSERVICES_WRITE=1.", "Оператор может включить запись через EVO_DEVSERVICES_WRITE=1."))
	}
	if err := op.checkRequired(args); err != nil {
		return nil, err
	}
	eng, err := r.devServicesEngine(ctx)
	if err != nil {
		return nil, err
	}
	preview := map[string]any{"operation": op.name, "project_id": eng.Config.ProjectID}
	for k, v := range args {
		switch k {
		case "value":
			preview["value_provided"] = true
		case "confirmed":
		default:
			preview[k] = v
		}
	}
	if op.impact != "" {
		preview["impact"] = op.impact
	}
	return &Plan{Preview: preview, Execute: func(ctx context.Context) (string, bool) {
		return r.executeDevServicesOp(ctx, op, args, eng)
	}}, nil
}

func (r *Registry) callDevServicesOp(ctx context.Context, op devServicesOp, args map[string]any) (string, bool) {
	if err := op.checkRequired(args); err != nil {
		return errResult(err), true
	}
	eng, err := r.devServicesEngine(ctx)
	if err != nil {
		return errResult(err), true
	}
	return r.executeDevServicesOp(ctx, op, args, eng)
}

func (op devServicesOp) checkRequired(args map[string]any) error {
	if op.pathID != "" && !isUUID(stringArg(args, op.pathID)) {
		return usageErr("A resource UUID is required", "Требуется UUID ресурса")
	}
	for _, name := range op.required {
		if args[name] == nil {
			return clierrors.New(clierrors.CodeUsage,
				i18n.Tf("%s is required", "Нужен аргумент %s", name), "")
		}
	}
	return nil
}

func (r *Registry) executeDevServicesOp(ctx context.Context, op devServicesOp, args map[string]any, eng *engine.Engine) (string, bool) {
	ctx, cancel := callCtx(ctx)
	defer cancel()
	access, err := op.api.access(ctx, eng)
	if err != nil {
		return errResult(err), true
	}
	project := eng.Config.ProjectID
	path := op.path
	if op.pathID != "" {
		path = fmt.Sprintf(path, stringArg(args, op.pathID))
	}
	query := url.Values{}
	if op.page {
		query.Set("limit", fmt.Sprint(intArg(args, "limit", 50)))
		query.Set("offset", fmt.Sprint(intArg(args, "offset", 0)))
	}
	for _, key := range op.query {
		query.Set(key, stringArg(args, key))
	}
	target := access.base + project + path
	if len(query) != 0 {
		target += "?" + query.Encode()
	}
	var data map[string]any
	if op.body != nil {
		data = make(map[string]any, len(op.body))
		for _, key := range op.body {
			if value := args[key]; value != nil {
				data[key] = value
			}
		}
	}
	if op.name == "repo_create" {
		data["project_id"], data["type"] = project, "git"
		if _, present := data["visibility_level"]; !present {
			data["visibility_level"] = "private"
		}
	}
	if op.name == "workflow_app_create" {
		var repo edsRepository
		repoAccess, err := repoAPI.access(ctx, eng)
		if err != nil {
			return errResult(err), true
		}
		id := stringArg(args, "repository_id")
		if err := edsGet(ctx, edsHTTP, repoAccess.base+project+"/repository/"+id, repoAccess, &repo); err != nil {
			return errResult(err), true
		}
		if !strings.EqualFold(repo.ID, id) {
			return usageT("Repository not verified in the active project", "Репозиторий не подтверждён в активном проекте"), true
		}
	}
	if op.fields == nil {
		if err := edsRequest(ctx, edsHTTP, op.method, target, access, data, nil); err != nil {
			return errResult(err), true
		}
		return toJSON(map[string]any{"status": "ok"}), false
	}
	var response map[string]any
	if err := edsRequest(ctx, edsHTTP, op.method, target, access, data, &response); err != nil {
		return errResult(err), true
	}
	fields := op.fields
	if op.list != "" {
		fields = fieldSet{op.list: op.fields, "total": nil}
	}
	result := publicFields(response, fields)
	if op.method != http.MethodGet && len(result) == 0 {
		result["status"] = "ok"
	}
	return devServicesSafeAnswer(toJSON(result), access.secret)
}
