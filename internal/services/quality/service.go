package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/compat"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
)

type RepositoryRef struct {
	ProjectKey string
	Slug       string
}

type BuildStatusSetInput struct {
	Key         string
	State       string
	URL         string
	Name        string
	Description string
	Ref         string
	Parent      string
	BuildNumber string
	DurationMS  int64
}

type Service struct {
	client *openapigenerated.ClientWithResponses
}

func NewService(client *openapigenerated.ClientWithResponses) *Service {
	return &Service{client: client}
}

func (service *Service) SetBuildStatus(ctx context.Context, commitID string, input BuildStatusSetInput) error {
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	trimmedKey := strings.TrimSpace(input.Key)
	trimmedState := strings.TrimSpace(input.State)
	trimmedURL := strings.TrimSpace(input.URL)
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "build status key is required", nil)
	}
	if trimmedState == "" {
		return apperrors.New(apperrors.KindValidation, "build status state is required", nil)
	}
	if trimmedURL == "" {
		return apperrors.New(apperrors.KindValidation, "build status url is required", nil)
	}

	state := openapigenerated.RestBuildStatusState(strings.ToUpper(trimmedState))
	body := openapigenerated.AddBuildStatusJSONRequestBody{
		Key:   &trimmedKey,
		State: &state,
		Url:   &trimmedURL,
	}

	if strings.TrimSpace(input.Name) != "" {
		trimmedName := strings.TrimSpace(input.Name)
		body.Name = &trimmedName
	}
	if strings.TrimSpace(input.Description) != "" {
		trimmedDescription := strings.TrimSpace(input.Description)
		body.Description = &trimmedDescription
	}
	if strings.TrimSpace(input.Ref) != "" {
		trimmedRef := strings.TrimSpace(input.Ref)
		body.Ref = &trimmedRef
	}
	if strings.TrimSpace(input.Parent) != "" {
		trimmedParent := strings.TrimSpace(input.Parent)
		body.Parent = &trimmedParent
	}
	if strings.TrimSpace(input.BuildNumber) != "" {
		trimmedBuildNumber := strings.TrimSpace(input.BuildNumber)
		body.BuildNumber = &trimmedBuildNumber
	}
	if input.DurationMS > 0 {
		duration := input.DurationMS
		body.Duration = &duration
	}

	response, err := service.client.AddBuildStatusWithResponse(ctx, trimmedCommitID, body)
	if err != nil {
		return apperrors.Transport("failed to set build status", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetBuildStatuses(ctx context.Context, commitID string, maxResults int, orderBy string) ([]openapigenerated.RestBuildStatus, error) {
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if maxResults <= 0 {
		maxResults = 25
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestBuildStatus], error) {
			startValue, limitValue := float32(start), float32(limit)
			params := &openapigenerated.GetBuildStatusParams{Start: &startValue, Limit: &limitValue}
			if resolvedOrderBy := strings.TrimSpace(orderBy); resolvedOrderBy != "" {
				params.OrderBy = &resolvedOrderBy
			}

			response, err := service.client.GetBuildStatusWithResponse(ctx, trimmedCommitID, params)
			if err != nil {
				return openapi.Page[openapigenerated.RestBuildStatus]{}, apperrors.Transport("failed to get build statuses", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestBuildStatus]{}, err
			}

			page := response.JSON200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestBuildStatus]{}, nil
			}

			return openapi.Page[openapigenerated.RestBuildStatus]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) GetBuildStatusStats(ctx context.Context, commitID string) (openapigenerated.RestBuildStats, error) {
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return openapigenerated.RestBuildStats{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	response, err := service.client.GetBuildStatusStatsWithResponse(ctx, trimmedCommitID, &openapigenerated.GetBuildStatusStatsParams{})
	if err != nil {
		return openapigenerated.RestBuildStats{}, apperrors.Transport("failed to get build status stats", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestBuildStats{}, err
	}

	if response.JSON200 != nil {
		return *response.JSON200, nil
	}

	return openapigenerated.RestBuildStats{}, nil
}

func (service *Service) ListRequiredBuildChecks(ctx context.Context, repo RepositoryRef, maxResults int) ([]openapigenerated.RestRequiredBuildCondition, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = 25
	}

	checks, err := openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestRequiredBuildCondition], error) {
			startValue, limitValue := float32(start), float32(limit)
			response, err := service.client.GetPageOfRequiredBuildsMergeChecksWithResponse(ctx, repo.ProjectKey, repo.Slug,
				&openapigenerated.GetPageOfRequiredBuildsMergeChecksParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[openapigenerated.RestRequiredBuildCondition]{}, apperrors.Transport("failed to list required build merge checks", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestRequiredBuildCondition]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestRequiredBuildCondition]{}, nil
			}

			return openapi.Page[openapigenerated.RestRequiredBuildCondition]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
	if err != nil {
		return nil, err
	}
	if err := service.reportRequiredBuildScope(ctx, checks); err != nil {
		return nil, err
	}

	return checks, nil
}

// RefuseRequiredBuildRequest refuses a required build body that asks for what
// the instance's release lacks: a scope it would silently ignore
// (compat.RequiredBuildScope), or a DEFAULT_BRANCH matcher it refuses
// (compat.DefaultBranchMatcher). The release is only asked when the body asks
// for one of them.
func (service *Service) RefuseRequiredBuildRequest(ctx context.Context, payload map[string]any) error {
	if compat.AsksForRequiredBuildScope(payload) {
		if err := compat.RequiredBuildScope.Require(ctx, service.client); err != nil {
			return err
		}
	}
	if compat.NamesDefaultBranchMatcher(payload, "refMatcher", "exemptRefMatcher") {
		return compat.DefaultBranchMatcher.Require(ctx, service.client)
	}

	return nil
}

// reportRequiredBuildScope fills in the scope a release without it enforces,
// wherever Bitbucket left it out, so an older release reads the way the newest
// reports the same behaviour. The release is only asked when a scope is missing.
func (service *Service) reportRequiredBuildScope(ctx context.Context, checks []openapigenerated.RestRequiredBuildCondition) error {
	if !compat.RequiredBuildScopeUnreported(checks) {
		return nil
	}
	lacks, err := compat.RequiredBuildScope.LackedBy(ctx, service.client)
	if err != nil {
		return err
	}
	if lacks {
		compat.ReportRequiredBuildScope(checks)
	}

	return nil
}

// requiredBuildCheckMap is a created or updated check, with its scope reported,
// as the untyped object those commands return.
func (service *Service) requiredBuildCheckMap(ctx context.Context, check *openapigenerated.RestRequiredBuildCondition) (map[string]any, error) {
	if check == nil {
		return map[string]any{}, nil
	}
	checks := []openapigenerated.RestRequiredBuildCondition{*check}
	if err := service.reportRequiredBuildScope(ctx, checks); err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(checks[0])
	if err != nil {
		return nil, apperrors.New(apperrors.KindInternal, "failed to encode required build merge check response", err)
	}

	parsed := map[string]any{}
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		return nil, apperrors.New(apperrors.KindPermanent, "failed to decode required build merge check response", err)
	}

	return parsed, nil
}

func (service *Service) CreateRequiredBuildCheck(ctx context.Context, repo RepositoryRef, payload map[string]any) (map[string]any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	if err := service.RefuseRequiredBuildRequest(ctx, payload); err != nil {
		return nil, err
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, apperrors.New(apperrors.KindValidation, "invalid required build check payload", err)
	}

	response, err := service.client.CreateRequiredBuildsMergeCheckWithBodyWithResponse(
		ctx,
		repo.ProjectKey,
		repo.Slug,
		"application/json",
		bytes.NewReader(rawPayload),
	)
	if err != nil {
		return nil, apperrors.Transport("failed to create required build merge check", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	return service.requiredBuildCheckMap(ctx, response.ApplicationjsonCharsetUTF8200)
}

func (service *Service) UpdateRequiredBuildCheck(ctx context.Context, repo RepositoryRef, id int64, payload map[string]any) (map[string]any, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if id <= 0 {
		return nil, apperrors.New(apperrors.KindValidation, "required build merge check id must be > 0", nil)
	}

	if err := service.RefuseRequiredBuildRequest(ctx, payload); err != nil {
		return nil, err
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, apperrors.New(apperrors.KindValidation, "invalid required build merge check payload", err)
	}

	response, err := service.client.UpdateRequiredBuildsMergeCheckWithBodyWithResponse(
		ctx,
		repo.ProjectKey,
		repo.Slug,
		id,
		"application/json",
		bytes.NewReader(rawPayload),
	)
	if err != nil {
		return nil, apperrors.Transport("failed to update required build merge check", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	return service.requiredBuildCheckMap(ctx, response.ApplicationjsonCharsetUTF8200)
}

func (service *Service) DeleteRequiredBuildCheck(ctx context.Context, repo RepositoryRef, id int64) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	if id <= 0 {
		return apperrors.New(apperrors.KindValidation, "required build merge check id must be > 0", nil)
	}

	response, err := service.client.DeleteRequiredBuildsMergeCheckWithResponse(ctx, repo.ProjectKey, repo.Slug, id)
	if err != nil {
		return apperrors.Transport("failed to delete required build merge check", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) ListReports(ctx context.Context, repo RepositoryRef, commitID string, maxResults int) ([]openapigenerated.RestInsightReport, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if maxResults <= 0 {
		maxResults = 25
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestInsightReport], error) {
			startValue, limitValue := float32(start), float32(limit)
			response, err := service.client.GetReportsWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID,
				&openapigenerated.GetReportsParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[openapigenerated.RestInsightReport]{}, apperrors.Transport("failed to list code insight reports", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestInsightReport]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestInsightReport]{}, nil
			}

			return openapi.Page[openapigenerated.RestInsightReport]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) SetReport(ctx context.Context, repo RepositoryRef, commitID string, key string, request openapigenerated.SetACodeInsightsReportJSONRequestBody) (openapigenerated.RestInsightReport, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestInsightReport{}, err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return openapigenerated.RestInsightReport{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return openapigenerated.RestInsightReport{}, apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}

	response, err := service.client.SetACodeInsightsReportWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedKey, request)
	if err != nil {
		return openapigenerated.RestInsightReport{}, apperrors.Transport("failed to set code insights report", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestInsightReport{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestInsightReport{}, nil
}

func (service *Service) GetReport(ctx context.Context, repo RepositoryRef, commitID string, key string) (openapigenerated.RestInsightReport, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestInsightReport{}, err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return openapigenerated.RestInsightReport{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return openapigenerated.RestInsightReport{}, apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}

	response, err := service.client.GetACodeInsightsReportWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedKey)
	if err != nil {
		return openapigenerated.RestInsightReport{}, apperrors.Transport("failed to get code insights report", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestInsightReport{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestInsightReport{}, nil
}

func (service *Service) DeleteReport(ctx context.Context, repo RepositoryRef, commitID string, key string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}

	response, err := service.client.DeleteACodeInsightsReportWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedKey)
	if err != nil {
		return apperrors.Transport("failed to delete code insights report", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) AddAnnotations(ctx context.Context, repo RepositoryRef, commitID string, key string, annotations []openapigenerated.RestSingleAddInsightAnnotationRequest) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}
	if len(annotations) == 0 {
		return apperrors.New(apperrors.KindValidation, "at least one annotation is required", nil)
	}

	body := openapigenerated.AddAnnotationsJSONRequestBody{Annotations: &annotations}
	response, err := service.client.AddAnnotationsWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedKey, body)
	if err != nil {
		return apperrors.Transport("failed to add code insights annotations", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) ListAnnotations(ctx context.Context, repo RepositoryRef, commitID string, key string) ([]openapigenerated.RestInsightAnnotation, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return nil, apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}

	response, err := service.client.GetCodeInsightsAnnotationsForReportWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedKey)
	if err != nil {
		return nil, apperrors.Transport("failed to list code insights annotations", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}
	if response.ApplicationjsonCharsetUTF8200 == nil || response.ApplicationjsonCharsetUTF8200.Annotations == nil {
		return []openapigenerated.RestInsightAnnotation{}, nil
	}

	return *response.ApplicationjsonCharsetUTF8200.Annotations, nil
}

func (service *Service) DeleteAnnotations(ctx context.Context, repo RepositoryRef, commitID string, key string, externalID string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}

	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	trimmedExternalID := strings.TrimSpace(externalID)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}
	if trimmedExternalID == "" {
		return apperrors.New(apperrors.KindValidation, "external annotation id is required", nil)
	}

	response, err := service.client.DeleteAnnotationsWithResponse(
		ctx,
		repo.ProjectKey,
		repo.Slug,
		trimmedCommitID,
		trimmedKey,
		&openapigenerated.DeleteAnnotationsParams{ExternalId: &trimmedExternalID},
	)
	if err != nil {
		return apperrors.Transport("failed to delete code insights annotations", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) AddScopedBuildStatus(ctx context.Context, repo RepositoryRef, commitID string, input BuildStatusSetInput) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	trimmedKey := strings.TrimSpace(input.Key)
	trimmedState := strings.TrimSpace(input.State)
	trimmedURL := strings.TrimSpace(input.URL)
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "build status key is required", nil)
	}
	if trimmedState == "" {
		return apperrors.New(apperrors.KindValidation, "build status state is required", nil)
	}
	if trimmedURL == "" {
		return apperrors.New(apperrors.KindValidation, "build status url is required", nil)
	}

	state := openapigenerated.RestBuildStatusSetRequestState(strings.ToUpper(trimmedState))
	body := openapigenerated.RestBuildStatusSetRequest{
		Key:   trimmedKey,
		State: state,
		Url:   trimmedURL,
	}

	if strings.TrimSpace(input.Name) != "" {
		trimmedName := strings.TrimSpace(input.Name)
		body.Name = &trimmedName
	}
	if strings.TrimSpace(input.Description) != "" {
		trimmedDescription := strings.TrimSpace(input.Description)
		body.Description = &trimmedDescription
	}
	if strings.TrimSpace(input.Ref) != "" {
		trimmedRef := strings.TrimSpace(input.Ref)
		body.Ref = &trimmedRef
	}
	if strings.TrimSpace(input.Parent) != "" {
		trimmedParent := strings.TrimSpace(input.Parent)
		body.Parent = &trimmedParent
	}
	if strings.TrimSpace(input.BuildNumber) != "" {
		trimmedBuildNumber := strings.TrimSpace(input.BuildNumber)
		body.BuildNumber = &trimmedBuildNumber
	}
	if input.DurationMS > 0 {
		duration := input.DurationMS
		body.Duration = &duration
	}

	rawPayload, err := json.Marshal(body)
	if err != nil {
		return apperrors.New(apperrors.KindValidation, "invalid build status payload", err)
	}

	response, err := service.client.AddRepositoryBuildStatusWithBodyWithResponse(
		ctx,
		repo.ProjectKey,
		repo.Slug,
		trimmedCommitID,
		"application/json",
		bytes.NewReader(rawPayload),
	)
	if err != nil {
		return apperrors.Transport("failed to add build status", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetScopedBuildStatus(ctx context.Context, repo RepositoryRef, commitID string, key string) (openapigenerated.RestBuildStatus, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestBuildStatus{}, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return openapigenerated.RestBuildStatus{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return openapigenerated.RestBuildStatus{}, apperrors.New(apperrors.KindValidation, "build status key is required", nil)
	}

	params := &openapigenerated.GetRepositoryBuildStatusParams{Key: trimmedKey}
	response, err := service.client.GetRepositoryBuildStatusWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, params)
	if err != nil {
		return openapigenerated.RestBuildStatus{}, apperrors.Transport("failed to get build status", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestBuildStatus{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 == nil {
		return openapigenerated.RestBuildStatus{}, nil
	}

	status := *response.ApplicationjsonCharsetUTF8200
	// A release before compat.BuildStatusRepository names no repository on the
	// status; the newest names the one it was read through, which is this one.
	// The release is only asked when the repository is missing, and a failure to
	// ask fails the read: a status printed without knowing which it is would be
	// the commit-level shape, which is a different thing.
	if status.ProjectKey == nil && status.RepositorySlug == nil {
		lacks, err := compat.BuildStatusRepository.LackedBy(ctx, service.client)
		if err != nil {
			return openapigenerated.RestBuildStatus{}, err
		}
		if lacks {
			projectKey, slug := repo.ProjectKey, repo.Slug
			status.ProjectKey, status.RepositorySlug = &projectKey, &slug
		}
	}

	return status, nil
}

func (service *Service) DeleteScopedBuildStatus(ctx context.Context, repo RepositoryRef, commitID string, key string) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedKey := strings.TrimSpace(key)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "build status key is required", nil)
	}

	params := &openapigenerated.DeleteRepositoryBuildStatusParams{Key: trimmedKey}
	response, err := service.client.DeleteRepositoryBuildStatusWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, params)
	if err != nil {
		return apperrors.Transport("failed to delete build status", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) GetMultipleBuildStatusStats(ctx context.Context, commitIDs []string) (map[string]openapigenerated.RestBuildStats, error) {
	if len(commitIDs) == 0 {
		return nil, apperrors.New(apperrors.KindValidation, "at least one commit id is required", nil)
	}

	cleanedCommits := make([]string, 0, len(commitIDs))
	for _, c := range commitIDs {
		trimmed := strings.TrimSpace(c)
		if trimmed != "" {
			cleanedCommits = append(cleanedCommits, trimmed)
		}
	}
	if len(cleanedCommits) == 0 {
		return nil, apperrors.New(apperrors.KindValidation, "at least one non-empty commit id is required", nil)
	}

	response, err := service.client.GetMultipleBuildStatusStatsWithResponse(ctx, cleanedCommits)
	if err != nil {
		return nil, apperrors.Transport("failed to get multiple build status stats", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	if response.JSON200 != nil {
		raw, err := json.Marshal(*response.JSON200)
		if err != nil {
			return nil, apperrors.New(apperrors.KindInternal, "failed to marshal build status stats", err)
		}
		var result map[string]openapigenerated.RestBuildStats
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, apperrors.New(apperrors.KindPermanent, "failed to unmarshal build status stats", err)
		}
		return result, nil
	}

	return map[string]openapigenerated.RestBuildStats{}, nil
}

func (service *Service) CreateOrUpdateDeployment(ctx context.Context, repo RepositoryRef, commitID string, request openapigenerated.RestDeploymentSetRequest) (openapigenerated.RestDeployment, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestDeployment{}, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return openapigenerated.RestDeployment{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	rawPayload, err := json.Marshal(request)
	if err != nil {
		return openapigenerated.RestDeployment{}, apperrors.New(apperrors.KindValidation, "invalid deployment payload", err)
	}

	response, err := service.client.CreateOrUpdateDeploymentWithBodyWithResponse(
		ctx,
		repo.ProjectKey,
		repo.Slug,
		trimmedCommitID,
		"application/json",
		bytes.NewReader(rawPayload),
	)
	if err != nil {
		return openapigenerated.RestDeployment{}, apperrors.Transport("failed to create or update deployment", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestDeployment{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestDeployment{}, nil
}

func (service *Service) GetDeployment(ctx context.Context, repo RepositoryRef, commitID string, params openapigenerated.GetDeploymentParams) (openapigenerated.RestDeployment, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestDeployment{}, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return openapigenerated.RestDeployment{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	response, err := service.client.GetDeploymentWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, &params)
	if err != nil {
		return openapigenerated.RestDeployment{}, apperrors.Transport("failed to get deployment", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestDeployment{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestDeployment{}, nil
}

func (service *Service) DeleteDeployment(ctx context.Context, repo RepositoryRef, commitID string, params openapigenerated.DeleteDeploymentParams) error {
	if err := validateRepositoryRef(repo); err != nil {
		return err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	response, err := service.client.DeleteDeploymentWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, &params)
	if err != nil {
		return apperrors.Transport("failed to delete deployment", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) SetAnnotation(ctx context.Context, repo RepositoryRef, commitID string, reportKey string, externalID string, request openapigenerated.RestSingleAddInsightAnnotationRequest) (openapigenerated.RestInsightAnnotation, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestInsightAnnotation{}, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	trimmedReportKey := strings.TrimSpace(reportKey)
	trimmedExternalID := strings.TrimSpace(externalID)
	if trimmedCommitID == "" {
		return openapigenerated.RestInsightAnnotation{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}
	if trimmedReportKey == "" {
		return openapigenerated.RestInsightAnnotation{}, apperrors.New(apperrors.KindValidation, "report key is required", nil)
	}
	if trimmedExternalID == "" {
		return openapigenerated.RestInsightAnnotation{}, apperrors.New(apperrors.KindValidation, "external id is required", nil)
	}

	response, err := service.client.SetAnnotationWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, trimmedReportKey, trimmedExternalID, request)
	if err != nil {
		return openapigenerated.RestInsightAnnotation{}, apperrors.Transport("failed to set code insights annotation", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestInsightAnnotation{}, err
	}

	var result openapigenerated.RestInsightAnnotation
	if len(response.Body) > 0 {
		if err := json.Unmarshal(response.Body, &result); err != nil {
			return openapigenerated.RestInsightAnnotation{}, apperrors.New(apperrors.KindPermanent, "failed to decode code insights annotation response", err)
		}
	}

	return result, nil
}

func (service *Service) ListCommitAnnotations(ctx context.Context, repo RepositoryRef, commitID string, params openapigenerated.GetCodeInsightsAnnotationsForCommitParams) ([]openapigenerated.RestInsightAnnotation, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	trimmedCommitID := strings.TrimSpace(commitID)
	if trimmedCommitID == "" {
		return nil, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	response, err := service.client.GetCodeInsightsAnnotationsForCommitWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedCommitID, &params)
	if err != nil {
		return nil, apperrors.Transport("failed to list commit annotations", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return nil, err
	}

	if response.ApplicationjsonCharsetUTF8200 == nil || response.ApplicationjsonCharsetUTF8200.Annotations == nil {
		return []openapigenerated.RestInsightAnnotation{}, nil
	}

	return *response.ApplicationjsonCharsetUTF8200.Annotations, nil
}

func validateRepositoryRef(repo RepositoryRef) error {
	return openapi.ValidateRepository(repo.ProjectKey, repo.Slug)
}
