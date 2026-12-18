package project

import (
	"context"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	"strings"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
)

type ListOptions struct {
	MaxResults int
	Start      int
	Name       string
}

type CreateInput struct {
	Key         string
	Name        string
	Description string
}

type UpdateInput struct {
	Name        string
	Description string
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

type Service struct {
	client *openapigenerated.ClientWithResponses
}

func NewService(client *openapigenerated.ClientWithResponses) *Service {
	return &Service{client: client}
}

func (service *Service) List(ctx context.Context, options ListOptions) ([]openapigenerated.RestProject, error) {
	if options.MaxResults <= 0 {
		options.MaxResults = 25
	}

	return openapi.PageThrough(ctx, options.Start, options.MaxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[openapigenerated.RestProject], error) {
			startValue, limitValue := float32(start), float32(limit)
			params := &openapigenerated.GetProjectsParams{Start: &startValue, Limit: &limitValue}
			if name := strings.TrimSpace(options.Name); name != "" {
				params.Name = &name
			}

			response, err := service.client.GetProjectsWithResponse(ctx, params)
			if err != nil {
				return openapi.Page[openapigenerated.RestProject]{}, apperrors.Transport("failed to list projects", err)
			}
			if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
				return openapi.Page[openapigenerated.RestProject]{}, err
			}

			page := response.ApplicationjsonCharsetUTF8200
			if page == nil || page.Values == nil {
				return openapi.Page[openapigenerated.RestProject]{}, nil
			}

			return openapi.Page[openapigenerated.RestProject]{
				Values:        *page.Values,
				IsLastPage:    page.IsLastPage,
				NextPageStart: openapi.Offset(page.NextPageStart),
			}, nil
		})
}

func (service *Service) Get(ctx context.Context, key string) (openapigenerated.RestProject, error) {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return openapigenerated.RestProject{}, apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}

	response, err := service.client.GetProjectWithResponse(ctx, trimmedKey)
	if err != nil {
		return openapigenerated.RestProject{}, apperrors.Transport("failed to get project", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestProject{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestProject{}, nil
}

func (service *Service) Create(ctx context.Context, input CreateInput) (openapigenerated.RestProject, error) {
	trimmedKey := strings.TrimSpace(input.Key)
	if trimmedKey == "" {
		return openapigenerated.RestProject{}, apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}

	trimmedName := strings.TrimSpace(input.Name)
	if trimmedName == "" {
		return openapigenerated.RestProject{}, apperrors.New(apperrors.KindValidation, "project name is required", nil)
	}

	body := openapigenerated.CreateProjectJSONRequestBody{
		Key:  &trimmedKey,
		Name: &trimmedName,
	}
	if trimmedDesc := strings.TrimSpace(input.Description); trimmedDesc != "" {
		body.Description = &trimmedDesc
	}

	response, err := service.client.CreateProjectWithResponse(ctx, body)
	if err != nil {
		return openapigenerated.RestProject{}, apperrors.Transport("failed to create project", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestProject{}, err
	}

	if response.ApplicationjsonCharsetUTF8201 != nil {
		return *response.ApplicationjsonCharsetUTF8201, nil
	}

	return openapigenerated.RestProject{}, nil
}

func (service *Service) Update(ctx context.Context, key string, input UpdateInput) (openapigenerated.RestProject, error) {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return openapigenerated.RestProject{}, apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}

	body := openapigenerated.UpdateProjectJSONRequestBody{}
	if trimmedName := strings.TrimSpace(input.Name); trimmedName != "" {
		body.Name = &trimmedName
	}
	if trimmedDesc := strings.TrimSpace(input.Description); trimmedDesc != "" {
		body.Description = &trimmedDesc
	}

	response, err := service.client.UpdateProjectWithResponse(ctx, trimmedKey, body)
	if err != nil {
		return openapigenerated.RestProject{}, apperrors.Transport("failed to update project", err)
	}
	if err := openapi.MapStatusError(response.StatusCode(), response.Body); err != nil {
		return openapigenerated.RestProject{}, err
	}

	if response.ApplicationjsonCharsetUTF8200 != nil {
		return *response.ApplicationjsonCharsetUTF8200, nil
	}

	return openapigenerated.RestProject{}, nil
}

func (service *Service) Delete(ctx context.Context, key string) error {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}

	response, err := service.client.DeleteProjectWithResponse(ctx, trimmedKey)
	if err != nil {
		return apperrors.Transport("failed to delete project", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}
func (service *Service) ListProjectPermissionUsers(ctx context.Context, projectKey string, maxResults int) ([]PermissionUser, error) {
	if strings.TrimSpace(projectKey) == "" {
		return nil, apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	if maxResults <= 0 {
		maxResults = 100
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[PermissionUser], error) {
			startValue, limitValue := float32(start), float32(limit)

			response, err := service.client.GetUsersWithProjectPermissionWithResponse(ctx, projectKey, &openapigenerated.GetUsersWithProjectPermissionParams{
				Start: &startValue,
				Limit: &limitValue,
			})
			if err != nil {
				return openapi.Page[PermissionUser]{}, apperrors.Transport("failed to list project user permissions", err)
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

func (service *Service) GrantProjectUserPermission(ctx context.Context, projectKey string, username string, permission string) error {
	if strings.TrimSpace(projectKey) == "" {
		return apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	trimmedUser := strings.TrimSpace(username)
	if trimmedUser == "" {
		return apperrors.New(apperrors.KindValidation, "username is required", nil)
	}

	normalizedPermission, err := normalizeProjectPermission(permission)
	if err != nil {
		return err
	}

	response, err := service.client.SetProjectPermissionForUsersWithResponse(ctx, projectKey, &openapigenerated.SetProjectPermissionForUsersParams{
		Name:       &trimmedUser,
		Permission: &normalizedPermission,
	})
	if err != nil {
		return apperrors.Transport("failed to grant project user permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) RevokeProjectUserPermission(ctx context.Context, projectKey string, username string) error {
	if strings.TrimSpace(projectKey) == "" {
		return apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	trimmedUser := strings.TrimSpace(username)
	if trimmedUser == "" {
		return apperrors.New(apperrors.KindValidation, "username is required", nil)
	}

	response, err := service.client.RevokeProjectPermissionsForUserWithResponse(ctx, projectKey, &openapigenerated.RevokeProjectPermissionsForUserParams{
		Name: &trimmedUser,
	})
	if err != nil {
		return apperrors.Transport("failed to revoke project user permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) ListProjectPermissionGroups(ctx context.Context, projectKey string, maxResults int) ([]PermissionGroup, error) {
	if strings.TrimSpace(projectKey) == "" {
		return nil, apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	if maxResults <= 0 {
		maxResults = 100
	}

	return openapi.PageThrough(ctx, 0, maxResults,
		func(ctx context.Context, start, limit int) (openapi.Page[PermissionGroup], error) {
			startValue, limitValue := float32(start), float32(limit)

			response, err := service.client.GetGroupsWithProjectPermissionWithResponse(ctx, projectKey, &openapigenerated.GetGroupsWithProjectPermissionParams{
				Start: &startValue,
				Limit: &limitValue,
			})
			if err != nil {
				return openapi.Page[PermissionGroup]{}, apperrors.Transport("failed to list project group permissions", err)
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

func (service *Service) GrantProjectGroupPermission(ctx context.Context, projectKey string, group string, permission string) error {
	if strings.TrimSpace(projectKey) == "" {
		return apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	trimmedGroup := strings.TrimSpace(group)
	if trimmedGroup == "" {
		return apperrors.New(apperrors.KindValidation, "group name is required", nil)
	}

	normalizedPermission, err := normalizeProjectPermission(permission)
	if err != nil {
		return err
	}

	response, err := service.client.SetProjectPermissionForGroupsWithResponse(ctx, projectKey, &openapigenerated.SetProjectPermissionForGroupsParams{
		Name:       &trimmedGroup,
		Permission: &normalizedPermission,
	})
	if err != nil {
		return apperrors.Transport("failed to grant project group permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func (service *Service) RevokeProjectGroupPermission(ctx context.Context, projectKey string, group string) error {
	if strings.TrimSpace(projectKey) == "" {
		return apperrors.New(apperrors.KindValidation, "project key is required", nil)
	}
	trimmedGroup := strings.TrimSpace(group)
	if trimmedGroup == "" {
		return apperrors.New(apperrors.KindValidation, "group name is required", nil)
	}

	response, err := service.client.RevokeProjectPermissionsForGroupWithResponse(ctx, projectKey, &openapigenerated.RevokeProjectPermissionsForGroupParams{
		Name: &trimmedGroup,
	})
	if err != nil {
		return apperrors.Transport("failed to revoke project group permission", err)
	}

	return openapi.MapStatusError(response.StatusCode(), response.Body)
}

func normalizeProjectPermission(permission string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(permission)) {
	case "PROJECT_READ":
		return "PROJECT_READ", nil
	case "PROJECT_WRITE":
		return "PROJECT_WRITE", nil
	case "PROJECT_ADMIN":
		return "PROJECT_ADMIN", nil
	default:
		return "", apperrors.New(apperrors.KindValidation, "permission must be one of PROJECT_READ, PROJECT_WRITE, PROJECT_ADMIN", nil)
	}
}
