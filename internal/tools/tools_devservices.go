// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cloud-ru/evo-cmcp/internal/engine"
	clierrors "github.com/cloud-ru/evo-cmcp/internal/errors"
	"github.com/cloud-ru/evo-cmcp/internal/httpretry"
	"github.com/cloud-ru/evo-cmcp/internal/i18n"
)

const (
	repoProjectURL        = "https://devtools.api.cloud.ru/repo/api/v1/project/"
	workflowIAMProjectURL = "https://pipeline.cloud.ru/public-api/v1/project/"
	workflowEDSProjectURL = "https://devtools.api.cloud.ru/workflow/v1/project/"
	edsMaxResponse        = 2 << 20
)

type devServicesAPI struct {
	authEnv string
	iamBase string
	edsBase string
}

var (
	repoAPI        = devServicesAPI{"EVO_REPO_AUTH", repoProjectURL, repoProjectURL}
	workflowAPI    = devServicesAPI{"EVO_WORKFLOW_AUTH", workflowIAMProjectURL, workflowEDSProjectURL}
	workflowRunAPI = devServicesAPI{"EVO_WORKFLOW_AUTH", "", workflowEDSProjectURL}
)

type devServicesAccess struct {
	base   string
	secret string
	bearer bool
}

// DevServicesMCPRestriction describes operator configuration, not a cloud
// key's permissions. It leaves API authorization to each service.
func DevServicesMCPRestriction(t Tool) string {
	if t.Group != "repo" && t.Group != "workflow" {
		return ""
	}
	if t.Decl.WorkflowEDSOnly && os.Getenv("EVO_WORKFLOW_AUTH") != "eds" {
		return "requires EVO_WORKFLOW_AUTH=eds"
	}
	if t.Mutating && os.Getenv("EVO_DEVSERVICES_WRITE") != "1" {
		return "requires EVO_DEVSERVICES_WRITE=1"
	}
	return ""
}

func (api devServicesAPI) access(ctx context.Context, eng *engine.Engine) (devServicesAccess, error) {
	switch os.Getenv(api.authEnv) {
	case "", "iam":
		if api.iamBase == "" {
			return devServicesAccess{}, clierrors.New(clierrors.CodeConfigInvalid,
				i18n.T("This operation is unavailable in IAM mode", "Операция недоступна в режиме IAM"),
				i18n.T("This endpoint requires EVO_WORKFLOW_AUTH=eds.", "Для этого метода требуется EVO_WORKFLOW_AUTH=eds."))
		}
		if eng.Auth == nil {
			return devServicesAccess{}, clierrors.New(clierrors.CodeAuthRequired,
				i18n.T("An authenticated evo profile is required", "Требуется профиль evo с настроенной авторизацией"), "")
		}
		token, err := eng.Auth.Token(ctx)
		if err != nil {
			return devServicesAccess{}, err
		}
		return devServicesAccess{base: api.iamBase, secret: token.Value, bearer: true}, nil
	case "eds":
		if !strings.EqualFold(eng.Config.ProjectID, os.Getenv("EDS_PROJECT_ID")) {
			return devServicesAccess{}, clierrors.New(clierrors.CodeConfigInvalid,
				i18n.T("EDS_PROJECT_ID must match the active evo project UUID", "EDS_PROJECT_ID должен совпадать с UUID активного проекта evo"), "")
		}
		key := os.Getenv("EDS_API_KEY")
		if strings.TrimSpace(key) == "" {
			return devServicesAccess{}, clierrors.New(clierrors.CodeAuthRequired,
				i18n.T("EDS API key is missing", "Нет API-ключа EDS"),
				i18n.T("Supply EDS_API_KEY in the evo process environment.", "Передайте EDS_API_KEY в окружение процесса evo."))
		}
		return devServicesAccess{base: api.edsBase, secret: key}, nil
	default:
		return devServicesAccess{}, clierrors.New(clierrors.CodeConfigInvalid,
			i18n.Tf("%s must be iam or eds", "%s должен быть iam или eds", api.authEnv), "")
	}
}

func edsHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		// Keep credentials on the fixed public API host in either mode.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var edsHTTP = edsHTTPClient()

// Decode only metadata. Full responses can contain credential-bearing clone
// URLs, repository URLs, pipeline configuration and snapshots.
type edsRepository struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Type          string `json:"type,omitempty"`
	Visibility    string `json:"visibility_level,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

type edsApplication struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status,omitempty"`
	Branch       string `json:"branch,omitempty"`
	RepositoryID string `json:"repository_id,omitempty"`
	PipelineID   string `json:"pipeline_id,omitempty"`
	RunID        string `json:"run_id,omitempty"`
	SpaceID      string `json:"space_id,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

type edsRun struct {
	ID         string `json:"id"`
	Branch     string `json:"branch,omitempty"`
	Status     string `json:"status,omitempty"`
	PipelineID string `json:"pipeline_id,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type edsRepositories struct {
	Repositories []edsRepository `json:"repositories"`
	Total        *int            `json:"total,omitempty"`
}

type edsApplications struct {
	Applications []edsApplication `json:"applications"`
	Total        *int             `json:"total,omitempty"`
}

type edsRuns struct {
	Runs  []edsRun `json:"runs"`
	Total *int     `json:"total,omitempty"`
}

func edsPageSchema(props map[string]any) map[string]any {
	props["limit"] = inRange(1, 100, intProp("Page size (default 50, max 100)."))
	props["offset"] = inRange(0, 2147483647, intProp("Page offset (default 0)."))
	return objSchema(props)
}

// edsRead wires a fixed project-relative API path. Tool schemas validate
// every path ID as a UUID; query arguments are encoded by url.Values.
func edsRead[T any](r *Registry, api devServicesAPI, path, idArg string, filters url.Values) Handler {
	return func(ctx context.Context, args map[string]any) (string, bool) {
		if idArg != "" && !isUUID(stringArg(args, idArg)) {
			return usageT("A resource UUID is required", "Требуется UUID ресурса"), true
		}
		eng, err := r.devServicesEngine(ctx)
		if err != nil {
			return errResult(err), true
		}
		project := eng.Config.ProjectID
		ctx, cancel := callCtx(ctx)
		defer cancel()
		access, err := api.access(ctx, eng)
		if err != nil {
			return errResult(err), true
		}

		target := access.base + project + path
		if idArg != "" {
			target += "/" + stringArg(args, idArg)
		} else {
			query := url.Values{
				"limit":  {strconv.Itoa(intArg(args, "limit", 50))},
				"offset": {strconv.Itoa(intArg(args, "offset", 0))},
			}
			for k, values := range filters {
				query[k] = values
			}
			for _, k := range []string{"search", "pipeline_id", "space_id"} {
				if value := stringArg(args, k); value != "" {
					query.Set(k, value)
				}
			}
			target += "?" + query.Encode()
		}

		var out T
		if err := edsGet(ctx, edsHTTP, target, access, &out); err != nil {
			return errResult(err), true
		}
		answer := toJSON(out)
		return devServicesSafeAnswer(answer, access.secret)
	}
}

func (r *Registry) devServicesEngine(ctx context.Context) (*engine.Engine, error) {
	eng, err := r.engineFor(ctx, nil)
	if err != nil {
		return nil, err
	}
	if !isUUID(eng.Config.ProjectID) {
		return nil, clierrors.New(clierrors.CodeConfigInvalid,
			i18n.T("The active evo project must be a UUID", "Активный проект evo должен быть UUID"), "")
	}
	return eng, nil
}

func devServicesSafeAnswer(answer, secret string) (string, bool) {
	encodedSecret, _ := json.Marshal(secret)
	if secret != "" && strings.Contains(answer, string(encodedSecret[1:len(encodedSecret)-1])) {
		return errResult(clierrors.New(clierrors.CodeAPIError,
			i18n.T("EDS API returned credential data", "API EDS вернул данные ключа доступа"), "")), true
	}
	return answer, false
}

func edsGet(ctx context.Context, client *http.Client, target string, access devServicesAccess, out any) error {
	return edsRequest(ctx, client, http.MethodGet, target, access, nil, out)
}

func edsRequest(ctx context.Context, client *http.Client, method, target string, access devServicesAccess, data map[string]any, out any) error {
	var requestBody io.Reader
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			return usageErr("Invalid DevServices request body", "Некорректные данные запроса DevServices")
		}
		requestBody = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, requestBody)
	if err != nil {
		return clierrors.New(clierrors.CodeAPIError, i18n.T("Invalid EDS API request", "Некорректный запрос к API EDS"), "")
	}
	if access.bearer {
		req.Header.Set("Authorization", "Bearer "+access.secret)
	} else {
		req.Header.Set("X-API-KEY", access.secret)
	}
	req.Header.Set("Accept", "application/json")
	if requestBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		if err := httpretry.NoteWrite(ctx); err != nil {
			return err
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return clierrors.New(clierrors.CodeAPIUnreachable, i18n.T("EDS API request failed", "Не удалось обратиться к API EDS"), "")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && (method == http.MethodGet || resp.StatusCode < 200 || resp.StatusCode >= 300) {
		code := clierrors.CodeAPIError
		hint := ""
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			code = clierrors.CodeAuthFailed
			hint = i18n.T("Check credentials for the selected authentication mode.", "Проверьте учётные данные выбранного режима авторизации.")
		case http.StatusForbidden:
			code = clierrors.CodeAuthFailed
			hint = i18n.T("Check that the authenticated account has the service role in the active project.", "Проверьте сервисную роль учётной записи в активном проекте.")
		case http.StatusNotFound:
			code = clierrors.CodeNotFound
		case http.StatusTooManyRequests:
			code = clierrors.CodeAPIRateLimited
		}
		// Never return an upstream error message or the raw response body.
		return clierrors.New(code, i18n.Tf("DevServices API returned HTTP %d", "API DevServices вернул HTTP %d", resp.StatusCode), hint)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, edsMaxResponse+1))
	size := len(body)
	body = bytes.TrimSpace(body)
	if err == nil && size == 0 && method != http.MethodGet {
		return nil
	}
	if err != nil || size > edsMaxResponse || len(body) == 0 || body[0] != '{' || json.Unmarshal(body, out) != nil {
		return clierrors.New(clierrors.CodeAPIError, i18n.T("Invalid or oversized EDS response", "Некорректный или слишком большой ответ EDS"), "")
	}
	return nil
}
