package commit

import (
	"context"
	"fmt"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	"strings"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
)

type RepositoryRef struct {
	ProjectKey string
	Slug       string
}

type ListOptions struct {
	MaxResults int
	Start      int
	Path       string
	Since      string
	Until      string
	Merges     string
}

type CompareOptions struct {
	From       string
	To         string
	MaxResults int
}

type Service struct {
	client *openapigenerated.ClientWithResponses
}

func NewService(client *openapigenerated.ClientWithResponses) *Service {
	return &Service{client: client}
}

func (service *Service) List(ctx context.Context, repo RepositoryRef, options ListOptions) ([]openapigenerated.RestCommit, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}
	if options.MaxResults <= 0 {
		options.MaxResults = 25
	}

	return openapi.PageThrough(ctx, options.Start, options.MaxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestCommit], error) {
			startValue, limitValue := float32(start), float32(limit)
			params := &openapigenerated.GetCommitsParams{Start: &startValue, Limit: &limitValue}
			if path := strings.TrimSpace(options.Path); path != "" {
				params.Path = &path
			}
			if since := strings.TrimSpace(options.Since); since != "" {
				params.Since = &since
			}
			if until := strings.TrimSpace(options.Until); until != "" {
				params.Until = &until
			}
			if merges := strings.TrimSpace(options.Merges); merges != "" {
				params.Merges = &merges
			}

			response, err := service.client.GetCommitsWithResponse(ctx, repo.ProjectKey, repo.Slug, params)
			if err != nil {
				return openapi.Page[openapigenerated.RestCommit]{}, apperrors.Transport("failed to list repository commits", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestCommit]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestCommit]{}, nil
			}

			return openapi.Page[openapigenerated.RestCommit]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) Get(ctx context.Context, repo RepositoryRef, commitID string) (openapigenerated.RestCommit, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return openapigenerated.RestCommit{}, err
	}

	trimmedID := strings.TrimSpace(commitID)
	if trimmedID == "" {
		return openapigenerated.RestCommit{}, apperrors.New(apperrors.KindValidation, "commit id is required", nil)
	}

	// A ref with a slash in it, feature/x or refs/heads/x, cannot be a path
	// segment: Bitbucket answers an encoded slash in the path with a 302 to an
	// HTML error page (observed on 10.4.3), so `bb commit get feature/x` failed
	// with a 400 page. The commit listing takes the ref as a query parameter, and
	// its first entry is the commit the ref points at.
	if strings.Contains(trimmedID, "/") {
		return service.getByListing(ctx, repo, trimmedID)
	}

	response, err := service.client.GetCommitWithResponse(ctx, repo.ProjectKey, repo.Slug, trimmedID, nil)
	if err != nil {
		return openapigenerated.RestCommit{}, apperrors.Transport("failed to get repository commit", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestCommit{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestCommit{}, nil
}

// getByListing reads the commit a ref points at as the first entry of the
// commit listing up to that ref.
func (service *Service) getByListing(ctx context.Context, repo RepositoryRef, ref string) (openapigenerated.RestCommit, error) {
	limit := float32(1)
	response, err := service.client.GetCommitsWithResponse(ctx, repo.ProjectKey, repo.Slug, &openapigenerated.GetCommitsParams{Until: &ref, Limit: &limit})
	if err != nil {
		return openapigenerated.RestCommit{}, apperrors.Transport("failed to get repository commit", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestCommit{}, err
	}

	page := response.ApplicationjsonCharsetUTF8200
	if page == nil || page.Values == nil || len(*page.Values) == 0 {
		return openapigenerated.RestCommit{}, apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no commit at %s", ref), nil)
	}

	return (*page.Values)[0], nil
}

func (service *Service) Compare(ctx context.Context, repo RepositoryRef, options CompareOptions) ([]openapigenerated.RestCommit, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	from := strings.TrimSpace(options.From)
	to := strings.TrimSpace(options.To)
	if from == "" || to == "" {
		return nil, apperrors.New(apperrors.KindValidation, "compare from and to refs are required", nil)
	}
	if options.MaxResults <= 0 {
		options.MaxResults = 25
	}

	// MaxResults caps, which is what ADR-074 says it means and what the flag
	// behind it promises. It was the page size with nothing capping anything,
	// so `bb commit compare --limit 5` walked to the last page and returned
	// every commit between the two refs -- the same defect as the branch
	// restriction listing, in the same shape.
	return openapi.PageThrough(ctx, 0, options.MaxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestCommit], error) {
			startValue, limitValue := float32(start), float32(limit)
			params := &openapigenerated.StreamCompareCommitsParams{
				From:  &from,
				To:    &to,
				Start: &startValue,
				Limit: &limitValue,
			}

			response, err := service.client.StreamCompareCommitsWithResponse(ctx, repo.ProjectKey, repo.Slug, params)
			if err != nil {
				return openapi.Page[openapigenerated.RestCommit]{}, apperrors.Transport("failed to compare commits", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestCommit]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestCommit]{}, nil
			}

			return openapi.Page[openapigenerated.RestCommit]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) ListTagsAndBranches(ctx context.Context, repo RepositoryRef, query string) ([]openapigenerated.RestMinimalRef, error) {
	if err := validateRepositoryRef(repo); err != nil {
		return nil, err
	}

	trimmedQuery := strings.TrimSpace(query)
	filter := &trimmedQuery
	if trimmedQuery == "" {
		filter = nil
	}

	refs := make([]openapigenerated.RestMinimalRef, 0)
	limit := float32(50)

	branchParams := &openapigenerated.GetBranchesParams{Limit: &limit, FilterText: filter}
	branchResp, err := service.client.GetBranchesWithResponse(ctx, repo.ProjectKey, repo.Slug, branchParams)
	if err != nil {
		return nil, apperrors.Transport("failed to query branches for refs", err)
	}
	if err := openapi.MapStatusError(branchResp.StatusCode(), branchResp.Body); err != nil {
		return nil, err
	}
	if branchResp.ApplicationjsonCharsetUTF8200 != nil && branchResp.ApplicationjsonCharsetUTF8200.Values != nil {
		for _, branch := range *branchResp.ApplicationjsonCharsetUTF8200.Values {
			var refType *openapigenerated.RestMinimalRefType
			if branch.Type != nil {
				if typeStr, ok := (*branch.Type).(string); ok {
					t := openapigenerated.RestMinimalRefType(typeStr)
					refType = &t
				}
			}
			refs = append(refs, openapigenerated.RestMinimalRef{
				Id:        branch.Id,
				DisplayId: branch.DisplayId,
				Type:      refType,
			})
		}
	}

	tagParams := &openapigenerated.GetTagsParams{Limit: &limit, FilterText: filter}
	tagResp, err := service.client.GetTagsWithResponse(ctx, repo.ProjectKey, repo.Slug, tagParams)
	if err != nil {
		return nil, apperrors.Transport("failed to query tags for refs", err)
	}
	if err := openapi.MapStatusError(tagResp.StatusCode(), tagResp.Body); err != nil {
		return nil, err
	}
	if tagResp.ApplicationjsonCharsetUTF8200 != nil && tagResp.ApplicationjsonCharsetUTF8200.Values != nil {
		for _, tag := range *tagResp.ApplicationjsonCharsetUTF8200.Values {
			var refType *openapigenerated.RestMinimalRefType
			if tag.Type != nil {
				t := openapigenerated.RestMinimalRefType(string(*tag.Type))
				refType = &t
			}
			refs = append(refs, openapigenerated.RestMinimalRef{
				Id:        tag.Id,
				DisplayId: tag.DisplayId,
				Type:      refType,
			})
		}
	}

	return refs, nil
}

func validateRepositoryRef(repo RepositoryRef) error {
	return openapi.ValidateRepository(repo.ProjectKey, repo.Slug)
}
