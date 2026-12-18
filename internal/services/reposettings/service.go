package reposettings

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	"io"
	"strconv"
	"strings"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/compat"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/services/webhookfields"
)

type RepositoryRef struct {
	ProjectKey string
	Slug       string
}

type PermissionUser struct {
	Name       string `json:"name"`
	Display    string `json:"display_name,omitempty"`
	Permission string `json:"permission,omitempty"`
}

type PermissionGroup struct {
	Name       string `json:"name"`
	Permission string `json:"permission,omitempty"`
}

type WebhookList struct {
	Count   int `json:"count"`
	Payload any `json:"payload"`
}

// WebhookCreateInput and WebhookUpdateInput are the shared shapes: repository
// webhooks and project webhooks are one object behind two routes, and the body
// shaping belongs with the object rather than once per route. WrittenWebhook is
// what a create or an update of either returns.
type (
	WebhookCreateInput = webhookfields.CreateInput
	WebhookUpdateInput = webhookfields.UpdateInput
	WrittenWebhook     = webhookfields.Written
)

type DefaultTask struct {
	Id            *int64              `json:"id,omitempty"`
	Description   *string             `json:"description,omitempty"`
	SourceMatcher *DefaultTaskMatcher `json:"sourceMatcher,omitempty"`
	TargetMatcher *DefaultTaskMatcher `json:"targetMatcher,omitempty"`
	// Scope tells the repository's own tasks from those it inherits from its
	// project, which its listing holds as well.
	Scope *DefaultTaskScope `json:"scope,omitempty"`
}

// DefaultTaskScope is where a task is defined: PROJECT or REPOSITORY.
type DefaultTaskScope struct {
	Type *string `json:"type,omitempty"`
}

type DefaultTaskMatcher struct {
	Id        *string                 `json:"id,omitempty"`
	DisplayId *string                 `json:"displayId,omitempty"`
	Type      *DefaultTaskMatcherType `json:"type,omitempty"`
}

// DefaultTaskMatcherType is the kind of ref a matcher reads its id as: ANY_REF,
// BRANCH or PATTERN.
type DefaultTaskMatcherType struct {
	Id *string `json:"id,omitempty"`
}

type Service struct {
	client *openapigenerated.ClientWithResponses
}

func NewService(client *openapigenerated.ClientWithResponses) *Service {
	return &Service{client: client}
}

// AllResults asks for every permission entry rather than a page of them.
//
// The listings took a page size and read to the end whatever it was, so this is
// what a caller that wants all of them now says.
const AllResults = 1_000_000

func (service *Service) ListRepositoryPermissionUsers(ctx context.Context, repo RepositoryRef, maxResults int) ([]PermissionUser, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = 100
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[PermissionUser], error) {
			startValue, limitValue := float32(start), float32(limit)
			response, err := service.client.GetUsersWithRepositoryPermissionWithResponse(ctx, repo.ProjectKey, repo.Slug,
				&openapigenerated.GetUsersWithRepositoryPermissionParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[PermissionUser]{}, apperrors.Transport("failed to list repository permissions", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[PermissionUser]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[PermissionUser]{}, nil
			}

			entries := make([]PermissionUser, 0, len(*page.Values))
			for _, value := range *page.Values {
				entry := PermissionUser{}
				if value.User != nil {
					entry.Name = value.User.Name
					entry.Display = value.User.DisplayName
				}
				if value.Permission != nil {
					entry.Permission = string(*value.Permission)
				}
				entries = append(entries, entry)
			}

			return openapi.Page[PermissionUser]{
				Values:        entries,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}
func (service *Service) ListRepositoryPermissionGroups(ctx context.Context, repo RepositoryRef, maxResults int) ([]PermissionGroup, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = 100
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[PermissionGroup], error) {
			startValue, limitValue := float32(start), float32(limit)
			response, err := service.client.GetGroupsWithRepositoryPermissionWithResponse(ctx, repo.ProjectKey, repo.Slug,
				&openapigenerated.GetGroupsWithRepositoryPermissionParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[PermissionGroup]{}, apperrors.Transport("failed to list repository group permissions", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[PermissionGroup]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[PermissionGroup]{}, nil
			}

			entries := make([]PermissionGroup, 0, len(*page.Values))
			for _, value := range *page.Values {
				entry := PermissionGroup{}
				if value.Group != nil && value.Group.Name != nil {
					entry.Name = *value.Group.Name
				}
				if value.Permission != nil {
					entry.Permission = *value.Permission
				}
				entries = append(entries, entry)
			}

			return openapi.Page[PermissionGroup]{
				Values:        entries,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) GrantRepositoryUserPermission(ctx context.Context, repo RepositoryRef, username string, permission string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedUser := strings.TrimSpace(username)
	if trimmedUser == "" {
		return apperrors.New(apperrors.KindValidation, "username is required", nil)
	}

	normalizedPermission, err := normalizeRepositoryPermission(permission)
	if err != nil {
		return err
	}

	response, err := service.client.SetRepositoryPermissionForUserWithResponse(ctx, repo.ProjectKey, repo.Slug, &openapigenerated.SetRepositoryPermissionForUserParams{
		Name:       []string{trimmedUser},
		Permission: openapigenerated.SetRepositoryPermissionForUserParamsPermission(normalizedPermission),
	})
	if err != nil {
		return apperrors.Transport("failed to grant repository permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) RevokeRepositoryUserPermission(ctx context.Context, repo RepositoryRef, username string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedUser := strings.TrimSpace(username)
	if trimmedUser == "" {
		return apperrors.New(apperrors.KindValidation, "username is required", nil)
	}

	response, err := service.client.RevokeRepositoryPermissionsForUserWithResponse(ctx, repo.ProjectKey, repo.Slug, &openapigenerated.RevokeRepositoryPermissionsForUserParams{
		Name: trimmedUser,
	})
	if err != nil {
		return apperrors.Transport("failed to revoke repository user permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GrantRepositoryGroupPermission(ctx context.Context, repo RepositoryRef, group string, permission string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedGroup := strings.TrimSpace(group)
	if trimmedGroup == "" {
		return apperrors.New(apperrors.KindValidation, "group name is required", nil)
	}

	normalizedPermission, err := normalizeRepositoryPermission(permission)
	if err != nil {
		return err
	}

	response, err := service.client.SetRepositoryPermissionForGroupWithResponse(ctx, repo.ProjectKey, repo.Slug, &openapigenerated.SetRepositoryPermissionForGroupParams{
		Name:       []string{trimmedGroup},
		Permission: openapigenerated.SetRepositoryPermissionForGroupParamsPermission(normalizedPermission),
	})
	if err != nil {
		return apperrors.Transport("failed to grant repository group permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) RevokeRepositoryGroupPermission(ctx context.Context, repo RepositoryRef, group string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedGroup := strings.TrimSpace(group)
	if trimmedGroup == "" {
		return apperrors.New(apperrors.KindValidation, "group name is required", nil)
	}

	response, err := service.client.RevokeRepositoryPermissionsForGroupWithResponse(ctx, repo.ProjectKey, repo.Slug, &openapigenerated.RevokeRepositoryPermissionsForGroupParams{
		Name: trimmedGroup,
	})
	if err != nil {
		return apperrors.Transport("failed to revoke repository group permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) ListRepositoryWebhooks(ctx context.Context, repo RepositoryRef) (WebhookList, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return WebhookList{}, err
	}

	response, err := service.client.FindRepositoryWebhooksWithResponse(ctx, repo.ProjectKey, repo.Slug, nil)
	if err != nil {
		return WebhookList{}, apperrors.Transport("failed to list repository webhooks", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return WebhookList{}, err
	}

	if !json.Valid(response.Body) {
		return WebhookList{}, apperrors.New(apperrors.KindPermanent, "invalid JSON payload from webhooks endpoint", nil)
	}

	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return WebhookList{}, apperrors.New(apperrors.KindPermanent, "failed to decode webhooks payload", err)
	}

	count := 0
	switch typed := payload.(type) {
	case []any:
		count = len(typed)
	case map[string]any:
		if values, ok := typed["values"].([]any); ok {
			count = len(values)
		}
	}

	return WebhookList{Count: count, Payload: payload}, nil
}

// CreateRepositoryWebhook creates a repository webhook, looks for it when the
// create's outcome is unknown, and reads back what it made (see
// webhookfields.CreateChecked).
func (service *Service) CreateRepositoryWebhook(ctx context.Context, repo RepositoryRef, input WebhookCreateInput) (WrittenWebhook, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return WrittenWebhook{}, err
	}

	return webhookfields.CreateChecked(ctx, input,
		func(ctx context.Context, start, limit int) (openapi.Page[json.RawMessage], error) {
			return service.repositoryWebhookPage(ctx, repo, start, limit)
		},
		func(ctx context.Context, body openapigenerated.RestWebhook) (any, error) {
			return service.createRepositoryWebhook(ctx, repo, body)
		},
		func(ctx context.Context, id string) (any, error) {
			return service.GetWebhook(ctx, repo, id)
		})
}

// FindRepositoryWebhook looks among a repository's webhooks for the one a
// create of input would make (see webhookfields.FindExisting), for a preview
// to say what the create would come to.
func (service *Service) FindRepositoryWebhook(ctx context.Context, repo RepositoryRef, input WebhookCreateInput) (webhookfields.Existing, bool, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return webhookfields.Existing{}, false, err
	}

	return webhookfields.FindInScope(ctx, input, func(ctx context.Context, start, limit int) (openapi.Page[json.RawMessage], error) {
		return service.repositoryWebhookPage(ctx, repo, start, limit)
	})
}

// repositoryWebhookPage reads one page of a repository's webhooks.
func (service *Service) repositoryWebhookPage(ctx context.Context, repo RepositoryRef, start, limit int) (openapi.Page[json.RawMessage], error) {
	response, err := service.client.FindRepositoryWebhooksWithResponse(ctx, repo.ProjectKey, repo.Slug, nil, openapi.PageQuery(start, limit))
	if err != nil {
		return openapi.Page[json.RawMessage]{}, apperrors.Transport("failed to list repository webhooks", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapi.Page[json.RawMessage]{}, err
	}

	return webhookfields.DecodePage(response.Body)
}

func (service *Service) createRepositoryWebhook(ctx context.Context, repo RepositoryRef, body openapigenerated.RestWebhook) (any, error) {
	response, err := service.client.CreateRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return nil, apperrors.Transport("failed to create repository webhook", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	if !json.Valid(response.Body) {
		return nil, nil
	}

	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode created webhook payload", err)
	}

	return payload, nil
}

func (service *Service) DeleteRepositoryWebhook(ctx context.Context, repo RepositoryRef, webhookID string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedWebhookID := strings.TrimSpace(webhookID)
	if trimmedWebhookID == "" {
		return apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}

	response, err := service.client.DeleteRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedWebhookID)
	if err != nil {
		return apperrors.Transport("failed to delete repository webhook", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetRepositoryPullRequestSettings(ctx context.Context, repo RepositoryRef) (map[string]any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	response, err := service.client.GetRepositoryPullRequestSettings(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return nil, apperrors.Transport("failed to get pull request settings", err)
	}
	body, readErr := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if readErr != nil {
		return nil, apperrors.Transport("failed to read pull request settings response", readErr)
	}

	if err := openapi.MapStatusError(response.StatusCode, body); err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, apperrors.New(apperrors.KindPermanent, "invalid JSON payload from pull request settings endpoint", nil)
	}

	payload := map[string]any{}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode pull request settings payload", err)
	}

	return payload, nil
}

func (service *Service) UpdateRepositoryPullRequestSettings(ctx context.Context, repo RepositoryRef, settings map[string]any) (map[string]any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	rawPayload, err := json.Marshal(settings)
	if err != nil {
		return nil, apperrors.New(apperrors.KindInternal, "failed to encode pull request settings update", err)
	}

	response, err := service.client.UpdateRepositoryPullRequestSettingsWithBody(ctx, repo.ProjectKey, repo.Slug, "application/json", bytes.NewReader(rawPayload))
	if err != nil {
		return nil, apperrors.Transport("failed to update pull request settings", err)
	}
	body, readErr := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if readErr != nil {
		return nil, apperrors.Transport("failed to read pull request settings update response", readErr)
	}
	if err := openapi.MapStatusError(response.StatusCode, body); err != nil {
		return nil, err
	}

	if len(bytes.TrimSpace(body)) == 0 || !json.Valid(body) {
		// Fallback for non-JSON response from some Bitbucket versions/endpoints
		return settings, nil
	}

	updated := map[string]any{}
	if err := json.Unmarshal(body, &updated); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode pull request settings update response", err)
	}

	return updated, nil
}

func (service *Service) UpdateRepositoryPullRequestRequiredAllTasks(ctx context.Context, repo RepositoryRef, required bool) (map[string]any, error) {
	return service.UpdateRepositoryPullRequestSettings(ctx, repo, map[string]any{"requiredAllTasksComplete": required})
}

func (service *Service) UpdateRepositoryPullRequestRequiredApproversCount(ctx context.Context, repo RepositoryRef, count int) (map[string]any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if count < 0 {
		return nil, apperrors.New(apperrors.KindValidation, "required approvers count must be >= 0", nil)
	}

	// The count goes as a plain number, and the object shape is the fallback.
	//
	// This was the other way round, on a comment saying the object was what
	// modern Bitbucket wanted. It is not: a running 10.x answers
	// {"requiredApprovers":{"enabled":true,"count":2}} with 400 "The number of
	// required approvals is invalid", and the plain number with 200 for every
	// count including zero. So every call spent a round trip on a request that
	// could not succeed, and then made the real one -- and it only recovered at
	// all because the message Bitbucket happens to use contains the word the
	// fallback sniffs for.
	//
	// The object shape is kept behind it rather than deleted, because a server
	// that wants it would otherwise have no path at all, and one failed request
	// on such a server is the cost this ordering moves off the common case.
	result, err := service.UpdateRepositoryPullRequestSettings(ctx, repo,
		map[string]any{"requiredApprovers": count})
	if err == nil {
		return result, nil
	}

	// Only fall back for a validation error that reads like the payload shape.
	// Our MapStatusError includes the body in the message.
	if !apperrors.IsKind(err, apperrors.KindValidation) ||
		(!strings.Contains(strings.ToLower(err.Error()), "invalid") && !strings.Contains(strings.ToLower(err.Error()), "payload")) {
		return nil, err
	}

	object := map[string]any{"enabled": count > 0, "count": count}
	if count == 0 {
		object = map[string]any{"enabled": false}
	}

	return service.UpdateRepositoryPullRequestSettings(ctx, repo,
		map[string]any{"requiredApprovers": object})
}

func (service *Service) ListRequiredBuildsMergeChecks(ctx context.Context, repo RepositoryRef) (any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	response, err := service.client.GetPageOfRequiredBuildsMergeChecksWithResponse(ctx, repo.ProjectKey, repo.Slug, nil)
	if err != nil {
		return nil, apperrors.Transport("failed to list required builds merge checks", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode merge checks payload", err)
	}

	// The scope a release before compat.RequiredBuildScope enforces and does
	// not report, filled in so the listing reads the way the newest release's
	// does. The release is only asked when a check leaves its scope out.
	page, decoded := payload.(map[string]any)
	if decoded && response.ApplicationjsonCharsetUTF8200 != nil && response.ApplicationjsonCharsetUTF8200.Values != nil &&
		compat.RequiredBuildScopeUnreported(*response.ApplicationjsonCharsetUTF8200.Values) {
		lacks, err := compat.RequiredBuildScope.LackedBy(ctx, service.client)
		if err != nil {
			return nil, err
		}
		if lacks {
			values, _ := page["values"].([]any)
			compat.ReportRequiredBuildScopeIn(values)
		}
	}

	return payload, nil
}

func validateRepositoryRef(repo RepositoryRef) error {
	return openapi.ValidateRepository(repo.ProjectKey, repo.Slug)
}

func normalizeRepositoryPermission(permission string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(permission)) {
	case "REPO_READ":
		return "REPO_READ", nil
	case "REPO_WRITE":
		return "REPO_WRITE", nil
	case "REPO_ADMIN":
		return "REPO_ADMIN", nil
	default:
		return "", apperrors.New(apperrors.KindValidation, "permission must be one of REPO_READ, REPO_WRITE, REPO_ADMIN", nil)
	}
}

func (service *Service) GetRepositoryAutoMergeSettings(ctx context.Context, repo RepositoryRef) (*openapigenerated.RestAutoMergeRestrictedSettings, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	response, err := service.client.GetRepositoryAutoMergeSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return nil, apperrors.Transport("failed to get auto-merge settings", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	return response.ApplicationjsonCharsetUTF8200, nil
}

func (service *Service) UpdateRepositoryAutoMergeSettings(ctx context.Context, repo RepositoryRef, enabled bool) (*openapigenerated.RestAutoMergeRestrictedSettings, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	body := openapigenerated.SetRepositoryAutoMergeSettingsJSONRequestBody{
		Enabled: &enabled,
	}
	response, err := service.client.SetRepositoryAutoMergeSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return nil, apperrors.Transport("failed to update auto-merge settings", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	return response.ApplicationjsonCharsetUTF8200, nil
}

func (service *Service) DeleteRepositoryAutoMergeSettings(ctx context.Context, repo RepositoryRef) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	response, err := service.client.DeleteRepositoryAutoMergeSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return apperrors.Transport("failed to delete auto-merge settings", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetRepositoryAutoDeclineSettings(ctx context.Context, repo RepositoryRef) (*openapigenerated.RestAutoDeclineSettings, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	response, err := service.client.GetRepositoryAutoDeclineSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return nil, apperrors.Transport("failed to get auto-decline settings", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	return response.ApplicationjsonCharsetUTF8200, nil
}

// UpdateRepositoryAutoDeclineSettings sets the repository's own auto-decline
// policy.
//
// Bitbucket wants the inactivity weeks on every write, a write that switches the
// policy off included: {"enabled": false} alone answers 400 "The parameter
// 'inactivityWeeks' is required" (OPENAPI-034). The weeks went only
// with an enable, so auto-decline could not be switched off at all. A caller that
// names no weeks keeps the ones in force, read first, so that turning the policy
// off does not also change how long it waits once it is back on.
func (service *Service) UpdateRepositoryAutoDeclineSettings(ctx context.Context, repo RepositoryRef, enabled bool, inactivityWeeks int32) (*openapigenerated.RestAutoDeclineSettings, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if inactivityWeeks <= 0 {
		current, err := service.GetRepositoryAutoDeclineSettings(ctx, repo)
		if err != nil {
			return nil, err
		}
		if current != nil && current.InactivityWeeks != nil {
			inactivityWeeks = *current.InactivityWeeks
		}
	}
	body := openapigenerated.SetRepositoryAutoDeclineSettingsJSONRequestBody{
		Enabled:         enabled,
		InactivityWeeks: inactivityWeeks,
	}
	response, err := service.client.SetRepositoryAutoDeclineSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return nil, apperrors.Transport("failed to update auto-decline settings", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	return response.ApplicationjsonCharsetUTF8200, nil
}

func (service *Service) DeleteRepositoryAutoDeclineSettings(ctx context.Context, repo RepositoryRef) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	response, err := service.client.DeleteRepositoryAutoDeclineSettingsWithResponse(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return apperrors.Transport("failed to delete auto-decline settings", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) ListRepositoryLabels(ctx context.Context, repo RepositoryRef) ([]string, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	response, err := service.client.GetAllLabelsForRepositoryWithResponse(ctx, repo.ProjectKey, repo.Slug, nil)
	if err != nil {
		return nil, apperrors.Transport("failed to list labels", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var page struct {
		Values []struct {
			Name string `json:"name"`
		} `json:"values"`
	}
	if len(response.Body) > 0 {
		if err := json.Unmarshal(response.Body, &page); err != nil {
			return nil, apperrors.New(apperrors.KindPermanent, "failed to decode labels list", err)
		}
	}
	labels := make([]string, len(page.Values))
	for i, v := range page.Values {
		labels[i] = v.Name
	}
	return labels, nil
}

func (service *Service) AddRepositoryLabel(ctx context.Context, repo RepositoryRef, labelName string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(labelName)
	if trimmed == "" {
		return apperrors.New(apperrors.KindValidation, "label name is required", nil)
	}
	body := openapigenerated.AddLabelJSONRequestBody{
		Name: &trimmed,
	}
	response, err := service.client.AddLabelWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return apperrors.Transport("failed to add repository label", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) RemoveRepositoryLabel(ctx context.Context, repo RepositoryRef, labelName string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(labelName)
	if trimmed == "" {
		return apperrors.New(apperrors.KindValidation, "label name is required", nil)
	}
	response, err := service.client.RemoveLabelWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmed)
	if err != nil {
		return apperrors.Transport("failed to remove repository label", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) WatchRepository(ctx context.Context, repo RepositoryRef) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	body := openapigenerated.WatchJSONRequestBody{}
	response, err := service.client.WatchWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return apperrors.Transport("failed to watch repository", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) UnwatchRepository(ctx context.Context, repo RepositoryRef) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	response, err := service.client.UnwatchWithResponse(ctx, repo.ProjectKey, repo.Slug)
	if err != nil {
		return apperrors.Transport("failed to unwatch repository", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

// ListDefaultTasks returns every default task of the repository: its own, and
// those it inherits from its project. Every page of them, where it used to
// return Bitbucket's first page of 25 alone, so a longer list was cut short and
// a task looked up by id on a later page was not found.
func (service *Service) ListDefaultTasks(ctx context.Context, repo RepositoryRef) ([]DefaultTask, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	return openapi.PageThrough(ctx, 0, AllResults,
		func(ctx context.Context, start, limit int) (openapi.Page[DefaultTask], error) {
			startValue, limitValue := float32(start), float32(limit)
			response, err := service.client.GetRepositoryDefaultTasksWithResponse(ctx, repo.ProjectKey, repo.Slug,
				&openapigenerated.GetRepositoryDefaultTasksParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[DefaultTask]{}, apperrors.Transport("failed to list default tasks", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[DefaultTask]{}, err
			}

			return decodeDefaultTaskPage(response.Body)
		})
}

// decodeDefaultTaskPage reads one page of a default-task listing, which the
// generated client leaves undecoded.
func decodeDefaultTaskPage(body []byte) (openapi.Page[DefaultTask], error) {
	var page struct {
		Values        []DefaultTask `json:"values"`
		IsLastPage    *bool         `json:"isLastPage"`
		NextPageStart *int          `json:"nextPageStart"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &page); err != nil {
			return openapi.Page[DefaultTask]{}, apperrors.New(apperrors.KindPermanent, "failed to decode default tasks list", err)
		}
	}

	return openapi.Page[DefaultTask]{Values: page.Values, IsLastPage: page.IsLastPage, NextPageStart: page.NextPageStart}, nil
}

func (service *Service) AddDefaultTask(ctx context.Context, repo RepositoryRef, description string, sourceRef *string, targetRef *string) (*DefaultTask, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(description)
	if trimmed == "" {
		return nil, apperrors.New(apperrors.KindValidation, "description is required", nil)
	}
	body := openapigenerated.RestDefaultTaskRequest{
		Description: trimmed,
	}
	// Both matchers are mandatory: the API rejects a default task that leaves
	// either one out, so an unset flag becomes an any-ref matcher.
	body.SourceMatcher = openapi.NewDefaultTaskSourceMatcher(sourceRef)
	body.TargetMatcher = openapi.NewDefaultTaskTargetMatcher(targetRef)

	response, err := service.client.AddRepositoryDefaultTaskWithResponse(ctx, repo.ProjectKey, repo.Slug, body)
	if err != nil {
		return nil, apperrors.Transport("failed to add default task", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var task DefaultTask
	if len(response.Body) > 0 {
		if err := json.Unmarshal(response.Body, &task); err != nil {
			return nil, apperrors.New(apperrors.KindPermanent, "failed to decode default task response", err)
		}
	}
	return &task, nil
}

func (service *Service) UpdateDefaultTask(ctx context.Context, repo RepositoryRef, taskId string, description string, sourceRef *string, targetRef *string) (*DefaultTask, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(taskId)
	if trimmedID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "task id is required", nil)
	}
	trimmed := strings.TrimSpace(description)
	if trimmed == "" {
		return nil, apperrors.New(apperrors.KindValidation, "description is required", nil)
	}
	// Both matchers are mandatory: the API rejects a default task that leaves
	// either one out. On create an unset flag rightly becomes an any-ref
	// matcher, and that reasoning was carried into update, where it is wrong:
	// there an unset flag means "leave it alone", not "widen it to everything".
	//
	// The effect was silent and one-directional. `default-task update
	// --description` on a task scoped to feature/* -> main reset both matchers
	// to the any-ref matcher, so a checklist meant for one branch pair started
	// applying to every pull request, and nothing in the output said so.
	if sourceRef == nil || targetRef == nil {
		current, err := service.GetDefaultTask(ctx, repo, trimmedID)
		if err != nil {
			return nil, err
		}
		if sourceRef == nil {
			sourceRef = matcherRef(current.SourceMatcher)
		}
		if targetRef == nil {
			targetRef = matcherRef(current.TargetMatcher)
		}
	}

	body := openapigenerated.RestDefaultTaskRequest{
		Description: trimmed,
	}
	body.SourceMatcher = openapi.NewDefaultTaskSourceMatcher(sourceRef)
	body.TargetMatcher = openapi.NewDefaultTaskTargetMatcher(targetRef)

	response, err := service.client.UpdateRepositoryDefaultTaskWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID, body)
	if err != nil {
		return nil, apperrors.Transport("failed to update default task", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var task DefaultTask
	if len(response.Body) > 0 {
		if err := json.Unmarshal(response.Body, &task); err != nil {
			return nil, apperrors.New(apperrors.KindPermanent, "failed to decode default task response", err)
		}
	}
	return &task, nil
}

// GetDefaultTask returns one default task by id: the repository's own, or one
// it inherits from its project, which Scope tells apart. There is no
// single-task endpoint, so the listing is the only way to read what a task
// currently says.
func (service *Service) GetDefaultTask(ctx context.Context, repo RepositoryRef, taskID string) (DefaultTask, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return DefaultTask{}, apperrors.New(apperrors.KindValidation, "task id is required", nil)
	}

	tasks, err := service.ListDefaultTasks(ctx, repo)
	if err != nil {
		return DefaultTask{}, err
	}

	for _, task := range tasks {
		if task.Id != nil && strconv.FormatInt(*task.Id, 10) == taskID {
			return task, nil
		}
	}

	return DefaultTask{}, apperrors.New(apperrors.KindNotFound,
		"default task "+taskID+" does not exist on "+repo.ProjectKey+"/"+repo.Slug, nil)
}

// matcherRef turns a matcher read back from the server into the ref a caller
// would have typed, so it can be sent again unchanged. Nil means any ref, which
// is what the matcher constructors already take.
func matcherRef(matcher *DefaultTaskMatcher) *string {
	if matcher == nil || matcher.Id == nil || openapi.IsAnyRefMatcherID(*matcher.Id) {
		return nil
	}

	return matcher.Id
}

func (service *Service) DeleteDefaultTask(ctx context.Context, repo RepositoryRef, taskId string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedID := strings.TrimSpace(taskId)
	if trimmedID == "" {
		return apperrors.New(apperrors.KindValidation, "task id is required", nil)
	}
	response, err := service.client.DeleteRepositoryDefaultTaskWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID)
	if err != nil {
		return apperrors.Transport("failed to delete default task", err)
	}
	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetWebhook(ctx context.Context, repo RepositoryRef, id string) (any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}
	response, err := service.client.GetRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID, nil)
	if err != nil {
		return nil, apperrors.Transport("failed to get webhook", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode webhook payload", err)
	}
	return payload, nil
}

// webhookForUpdate reads the current webhook as an update request body.
//
// The update endpoint replaces the webhook rather than patching it, so every
// field has to be sent back. Reading first is what lets --name on its own mean
// "change the name" instead of "clear the url and the events" -- which is what
// the flag help has always promised, and what the server rejected.
func (service *Service) webhookForUpdate(ctx context.Context, repo RepositoryRef, id string) (openapigenerated.RestWebhook, error) {
	response, err := service.client.GetRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, id, nil)
	if err != nil {
		return openapigenerated.RestWebhook{}, apperrors.Transport("failed to read the webhook before updating it", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestWebhook{}, err
	}

	var current openapigenerated.RestWebhook
	if err := json.Unmarshal(response.Body, &current); err != nil {
		return openapigenerated.RestWebhook{}, apperrors.New(apperrors.KindPermanent, "failed to decode the webhook being updated", err)
	}

	// Server-computed and scope-describing fields; sending them back says
	// nothing and invites the server to disagree with itself.
	current.Statistics = nil
	current.ScopeType = nil

	return current, nil
}

// UpdateWebhook updates a repository webhook and reads back what it stored (see
// webhookfields.ReadBack).
func (service *Service) UpdateWebhook(ctx context.Context, repo RepositoryRef, id string, input WebhookUpdateInput) (WrittenWebhook, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return WrittenWebhook{}, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return WrittenWebhook{}, apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}

	body, err := service.webhookForUpdate(ctx, repo, trimmedID)
	if err != nil {
		return WrittenWebhook{}, err
	}
	webhookfields.ApplyUpdate(&body, input)

	response, err := service.client.UpdateRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID, body)
	if err != nil {
		return WrittenWebhook{}, apperrors.Transport("failed to update webhook", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return WrittenWebhook{}, err
	}
	// Decoded although a read is what gets published: the answer stands in when
	// that read fails, and one that does not decode is no evidence the update
	// reached Bitbucket at all -- a proxy's login page answers 200 too -- so it
	// stays a failure.
	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return WrittenWebhook{}, apperrors.New(apperrors.KindPermanent, "failed to decode webhook payload", err)
	}

	return webhookfields.ReadBack(ctx, trimmedID, payload, body, func(ctx context.Context, id string) (any, error) {
		return service.GetWebhook(ctx, repo, id)
	}), nil
}

// TestWebhook asks the server to deliver a test payload to a webhook.
//
// The url query parameter is required in practice even though the specification
// marks it optional. Sending only webhookId makes the server throw an unhandled
// exception and answer 500 — verified directly against a live instance:
// webhookId alone returns 500, webhookId with url returns 200, url alone
// returns 200. That was #383, and it meant bb webhook test had never worked.
//
// The webhook is fetched to recover its url rather than requiring the caller to
// repeat something the server already knows. An explicit override is accepted
// because the endpoint is documented as "test connectivity to a specific
// endpoint", so testing a candidate url before saving it is a real use.
func (service *Service) TestWebhook(ctx context.Context, repo RepositoryRef, id string, overrideURL string) (any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}
	webhookIDVal, err := strconv.ParseInt(trimmedID, 10, 32)
	if err != nil {
		return nil, apperrors.New(apperrors.KindValidation, "webhook id must be an integer", err)
	}
	webhookID32 := int32(webhookIDVal)

	targetURL := strings.TrimSpace(overrideURL)
	if targetURL == "" {
		targetURL, err = service.webhookURL(ctx, repo, trimmedID)
		if err != nil {
			return nil, err
		}
	}

	params := &openapigenerated.TestRepositoryWebhookParams{
		WebhookId: &webhookID32,
		Url:       &targetURL,
	}
	body := openapigenerated.TestRepositoryWebhookJSONRequestBody{}

	response, err := service.client.TestRepositoryWebhookWithResponse(ctx, repo.ProjectKey, repo.Slug, params, body)
	if err != nil {
		return nil, apperrors.Transport("failed to test webhook", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode test webhook response", err)
	}
	return payload, nil
}

// webhookURL reads the stored url of a webhook, so testing one does not require
// the caller to supply what the server already holds.
func (service *Service) webhookURL(ctx context.Context, repo RepositoryRef, id string) (string, error) {
	payload, err := service.GetWebhook(ctx, repo, id)
	if err != nil {
		return "", err
	}

	webhook, ok := payload.(map[string]any)
	if !ok {
		return "", apperrors.New(apperrors.KindPermanent, "unexpected webhook payload shape", nil)
	}

	url, ok := webhook["url"].(string)
	if !ok || strings.TrimSpace(url) == "" {
		return "", apperrors.New(apperrors.KindNotFound, "webhook has no url to test; pass --url to test a specific endpoint", nil)
	}

	return url, nil
}

func (service *Service) GetWebhookStatistics(ctx context.Context, repo RepositoryRef, id string) (any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}
	response, err := service.client.GetRepositoryWebhookStatisticsWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID, nil)
	if err != nil {
		return nil, apperrors.Transport("failed to get statistics", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode statistics response", err)
	}
	return payload, nil
}

func (service *Service) GetWebhookStatisticsSummary(ctx context.Context, repo RepositoryRef, id string) (any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "webhook id is required", nil)
	}
	response, err := service.client.GetRepositoryWebhookStatisticsSummaryWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID)
	if err != nil {
		return nil, apperrors.Transport("failed to get statistics summary", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	var payload any
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode statistics summary response", err)
	}
	return payload, nil
}
