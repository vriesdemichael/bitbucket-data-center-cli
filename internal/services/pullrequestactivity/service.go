package pullrequestactivity

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/safederef"
	"io"
	"strconv"
	"strings"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/services/commentanchor"
)

type RepositoryRef struct {
	ProjectKey string `json:"project_key"`
	Slug       string `json:"slug"`
}

// AllResults asks for the whole timeline rather than a page of it.
//
// A thread summary counts what it was given, so a summary built from a capped
// timeline reports fewer open threads than there are and says nothing about the
// ones it did not see. Every caller that summarises has to ask for all of them.
const AllResults = 1_000_000

type ListOptions struct {
	MaxResults int `json:"limit"`
	Start      int `json:"start"`
}

type Activity struct {
	ID          int64                         `json:"id,omitempty"`
	Action      string                        `json:"action,omitempty"`
	CreatedDate int64                         `json:"created_date,omitempty"`
	Comment     *openapigenerated.RestComment `json:"comment,omitempty"`
	Raw         map[string]any                `json:"raw"`
}

type Service struct {
	client *openapigenerated.ClientWithResponses
}

func NewService(client *openapigenerated.ClientWithResponses) *Service {
	return &Service{client: client}
}

func (service *Service) List(ctx context.Context, repository RepositoryRef, pullRequestID string, options ListOptions) ([]Activity, error) {
	if err := validateRepositoryRef(repository); err != nil {
		return nil, err
	}

	resolvedID, err := normalizePullRequestID(pullRequestID)
	if err != nil {
		return nil, err
	}

	if options.MaxResults <= 0 {
		options.MaxResults = 25
	}
	if options.Start < 0 {
		return nil, apperrors.New(apperrors.KindValidation, "start must be greater than or equal to 0", nil)
	}

	return openapi.PageThrough(ctx, options.Start, options.MaxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[Activity], error) {
			startValue, limitValue := float32(start), float32(limit)

			// The raw method, as for every comment read (ADR-077): the wrapper
			// decodes the page into the generated model before anything here
			// sees it, and one activity it cannot hold fails the whole page.
			response, err := service.client.GetActivities(ctx, repository.ProjectKey, repository.Slug, resolvedID,
				&openapigenerated.GetActivitiesParams{Start: &startValue, Limit: &limitValue})
			if err != nil {
				return openapi.Page[Activity]{}, apperrors.Transport("failed to list pull request activities", err)
			}
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err != nil {
				return openapi.Page[Activity]{}, apperrors.Transport("failed to list pull request activities", err)
			}
			if response.StatusCode >= 400 {
				return openapi.Page[Activity]{}, mapActivityStatusError(response.StatusCode, body)
			}
			// A body that is not whole JSON is what a connection dropped
			// mid-response looks like: worth retrying, unlike one that is
			// whole and cannot be read.
			if !json.Valid(body) {
				return openapi.Page[Activity]{}, apperrors.Transport("failed to list pull request activities", io.ErrUnexpectedEOF)
			}

			page, err := decodeActivityPage(body)
			if err != nil {
				return openapi.Page[Activity]{}, apperrors.New(apperrors.KindInternal, "failed to decode pull request activities", err)
			}

			// The hand-decoded page carries isLastPage as a plain bool and the
			// next start as *int, so both are adapted rather than passed on.
			isLastPage := page.IsLastPage
			converted := openapi.Page[Activity]{Values: page.Values, IsLastPage: &isLastPage}
			if page.NextPageStart != nil {
				next := *page.NextPageStart
				converted.NextPageStart = &next
			}

			return converted, nil
		})
}

func ExtractComments(activities []Activity) []openapigenerated.RestComment {
	comments := make([]openapigenerated.RestComment, 0)
	seen := map[int64]struct{}{}

	for _, activity := range activities {
		if activity.Comment == nil {
			continue
		}

		comment := *activity.Comment
		if comment.Id != nil {
			if _, ok := seen[*comment.Id]; ok {
				continue
			}
			seen[*comment.Id] = struct{}{}
		}

		comments = append(comments, comment)
	}

	return comments
}

type activityPage struct {
	IsLastPage    bool       `json:"isLastPage"`
	NextPageStart *int       `json:"nextPageStart,omitempty"`
	Values        []Activity `json:"values"`
}

type rawActivity struct {
	ID            *int64                     `json:"id,omitempty"`
	Action        *string                    `json:"action,omitempty"`
	CreatedDate   *int64                     `json:"createdDate,omitempty"`
	Comment       *json.RawMessage           `json:"comment,omitempty"`
	CommentAnchor *json.RawMessage           `json:"commentAnchor,omitempty"`
	Raw           map[string]json.RawMessage `json:"-"`
}

func (activity *rawActivity) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	activity.Raw = raw

	type alias rawActivity
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}

	*activity = rawActivity(decoded)
	activity.Raw = raw
	return nil
}

type rawActivityPage struct {
	IsLastPage    bool          `json:"isLastPage"`
	NextPageStart *int          `json:"nextPageStart,omitempty"`
	Values        []rawActivity `json:"values"`
}

func decodeActivityPage(body []byte) (activityPage, error) {
	page := rawActivityPage{}
	if err := json.Unmarshal(body, &page); err != nil {
		return activityPage{}, err
	}

	results := make([]Activity, 0, len(page.Values))
	for _, item := range page.Values {
		mapped, err := mapActivity(item)
		if err != nil {
			return activityPage{}, err
		}
		results = append(results, mapped)
	}

	return activityPage{IsLastPage: page.IsLastPage, NextPageStart: page.NextPageStart, Values: results}, nil
}

func mapActivity(item rawActivity) (Activity, error) {
	mapped := Activity{
		ID:          safederef.Int64(item.ID),
		Action:      safederef.String(item.Action),
		CreatedDate: safederef.Int64(item.CreatedDate),
		Raw:         map[string]any{},
	}

	for key, value := range item.Raw {
		var decoded any
		if err := json.Unmarshal(value, &decoded); err != nil {
			return Activity{}, err
		}
		mapped.Raw[key] = decoded
	}

	if item.Comment != nil {
		normalized, err := normalizeCommentAnchorPaths(*item.Comment)
		if err != nil {
			return Activity{}, err
		}
		if item.CommentAnchor != nil {
			normalized, err = graftTimelineAnchor(normalized, *item.CommentAnchor)
			if err != nil {
				return Activity{}, err
			}
		}

		comment := openapigenerated.RestComment{}
		if err := json.Unmarshal(normalized, &comment); err != nil {
			return Activity{}, err
		}
		mapped.Comment = &comment
	}

	return mapped, nil
}

// graftTimelineAnchor moves an activity-level commentAnchor into the comment it
// belongs to, as that comment's anchor.
//
// Bitbucket 8.x places an inline comment's anchor beside the comment on the
// activity (commentAnchor) and leaves the comment itself without one; the
// releases inside the tested window nest it inside the comment. The thread view
// reads the anchor off the comment, so on 8.x every inline thread read as a
// pull-request-level one, and a caller with no file or line went back to
// guessing which code a review comment meant.
//
// An anchor already on the comment wins. Both shapes present means a server
// that moved the field and still sends the old one, and the comment's own is
// the one its other endpoints agree with.
func graftTimelineAnchor(commentJSON, anchorJSON json.RawMessage) (json.RawMessage, error) {
	var comment map[string]any
	if err := json.Unmarshal(commentJSON, &comment); err != nil {
		return nil, err
	}
	if comment == nil {
		return commentJSON, nil
	}
	if existing, present := comment["anchor"]; present && existing != nil {
		return commentJSON, nil
	}

	var anchor map[string]any
	if err := json.Unmarshal(anchorJSON, &anchor); err != nil {
		return nil, err
	}
	if anchor == nil {
		return commentJSON, nil
	}
	commentanchor.NormalizeAnchorPaths(anchor)

	comment["anchor"] = anchor
	return json.Marshal(comment)
}

// normalizeCommentAnchorPaths brings a timeline comment's anchor paths into the
// string form the generated model holds, as every comment read does (ADR-077).
// Without it, one inline comment in the wrong shape makes the whole activity
// page fail to decode, which is how pull requests with inline review comments
// once returned nothing at all.
func normalizeCommentAnchorPaths(raw json.RawMessage) (json.RawMessage, error) {
	return commentanchor.NormalizeResponsePaths(raw)
}

func validateRepositoryRef(repository RepositoryRef) error {
	return openapi.ValidateRepository(repository.ProjectKey, repository.Slug)
}

func normalizePullRequestID(pullRequestID string) (string, error) {
	trimmed := strings.TrimSpace(pullRequestID)
	if trimmed == "" {
		return "", apperrors.New(apperrors.KindValidation, "pull request id is required", nil)
	}
	if _, err := strconv.Atoi(trimmed); err != nil {
		return "", apperrors.New(apperrors.KindValidation, "pull request id must be a number", err)
	}

	return trimmed, nil
}

func mapActivityStatusError(statusCode int, body []byte) error {
	if statusCode == 404 {
		// Preserve the shared route-missing classification so callers can tell
		// "this server has no activity endpoint" from "this pull request does
		// not exist" and degrade only for the former.
		if openapi.IsRouteMissing(openapi.MapStatusError(statusCode, body)) {
			return apperrors.New(apperrors.KindNotFound, "pull request activity not found", openapi.ErrRouteMissing)
		}
		return apperrors.New(apperrors.KindNotFound, "pull request activity not found", nil)
	}
	message := fmt.Sprintf("pull request activity request failed with status %d", statusCode)

	switch statusCode {
	case 400:
		return apperrors.New(apperrors.KindValidation, message, nil)
	case 401:
		// Bitbucket's exception says whether it refused the login or the permission.
		return apperrors.New(apperrors.KindOf(openapi.MapStatusError(statusCode, body)), message, nil)
	case 403:
		// Reported as authorization rather than internal so callers can treat a
		// token that may not read the timeline as "unavailable here" instead of
		// as a server fault.
		return apperrors.New(apperrors.KindAuthorization, message, nil)
	}

	return apperrors.New(apperrors.KindInternal, message, nil)
}
