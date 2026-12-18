package reviewergroupcmd

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/dryrunpreview"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/inherited"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/jsonoutput"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/preflight"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/reposel"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/result"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli/style"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
	reviewerservice "github.com/vriesdemichael/bitbucket-data-center-cli/internal/services/reviewer"
)

type PermissionChecker interface {
	CheckRepoPermission(ctx context.Context, projectKey, repoSlug string, permission openapigenerated.SearchRepositoriesParamsPermission) error
	CheckProjectAdmin(ctx context.Context, projectKey string) error
}

type Dependencies struct {
	JSONEnabled         func() bool
	DryRunEnabled       func() bool
	LoadConfig          func() (config.AppConfig, error)
	LoadConfigAndClient func() (config.AppConfig, *openapigenerated.ClientWithResponses, error)
	WriteJSON           func(io.Writer, any) error
	PermissionChecker   func(*openapigenerated.ClientWithResponses) PermissionChecker
}

func (d Dependencies) withDefaults() Dependencies {
	if d.JSONEnabled == nil {
		d.JSONEnabled = func() bool { return false }
	}
	if d.DryRunEnabled == nil {
		d.DryRunEnabled = func() bool { return false }
	}
	if d.LoadConfig == nil {
		d.LoadConfig = func() (config.AppConfig, error) {
			return config.LoadFromEnv()
		}
	}
	if d.LoadConfigAndClient == nil {
		d.LoadConfigAndClient = func() (config.AppConfig, *openapigenerated.ClientWithResponses, error) {
			cfg, err := d.LoadConfig()
			if err != nil {
				return config.AppConfig{}, nil, err
			}
			client, err := openapi.NewClientWithResponsesFromConfig(cfg)
			if err != nil {
				return config.AppConfig{}, nil, err
			}
			return cfg, client, nil
		}
	}
	if d.WriteJSON == nil {
		d.WriteJSON = func(w io.Writer, v any) error {
			return jsonoutput.Write(w, v)
		}
	}
	return d
}

func New(deps Dependencies) *cobra.Command {
	d := deps.withDefaults()

	var projectKey string
	var repositorySelector string
	var nameFlag string
	var descriptionFlag string
	var usersFlag []string

	reviewerGroupCmd := &cobra.Command{
		Use:   "reviewer-group",
		Short: "Create, list and change reviewer groups and their members",
	}

	reviewerGroupCmd.PersistentFlags().StringVar(&projectKey, "project", "", "Project key")
	reviewerGroupCmd.PersistentFlags().StringVar(&repositorySelector, "repo", "", "Repository as PROJECT/slug")
	reposel.MarkInsteadOfRepo(reviewerGroupCmd.PersistentFlags(), "project")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List reviewer groups",
		Example: `  # A repository's reviewer groups and their members
  bb reviewer-group list --repo PROJ/repo

  # A project's
  bb reviewer-group list --project PROJ`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if projectKey != "" && repositorySelector != "" {
				return apperrors.New(apperrors.KindValidation, "cannot specify both --project and --repo", nil)
			}

			cfg, client, err := d.LoadConfigAndClient()
			if err != nil {
				return err
			}

			service := reviewerservice.NewService(client)

			if repositorySelector != "" {
				pk, slug, err := reposel.Resolve(repositorySelector, cfg)
				if err != nil {
					return err
				}
				groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
				if err != nil {
					return err
				}
				if d.JSONEnabled() {
					return d.WriteJSON(cmd.OutOrStdout(), Groups{ReviewerGroups: groupsFrom(groups)})
				}
				printReviewerGroups(cmd, groups)
				return nil
			}

			if projectKey == "" {
				projectKey = cfg.ProjectKey
			}
			if projectKey == "" {
				return apperrors.New(apperrors.KindValidation, "project key is required (use --project or --repo)", nil)
			}

			groups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
			if err != nil {
				return err
			}
			if d.JSONEnabled() {
				return d.WriteJSON(cmd.OutOrStdout(), Groups{ReviewerGroups: groupsFrom(groups)})
			}
			printReviewerGroups(cmd, groups)
			return nil
		},
	}
	reviewerGroupCmd.AddCommand(listCmd)

	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a reviewer group",
		Example: `  # A group of reviewers for one repository
  bb reviewer-group create backend-team --repo PROJ/repo --users alice,bob

  # For every repository of a project
  bb reviewer-group create backend-team --project PROJ --users alice,bob \
    --description "Owners of the backend services"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if projectKey != "" && repositorySelector != "" {
				return apperrors.New(apperrors.KindValidation, "cannot specify both --project and --repo", nil)
			}

			// Refused here rather than by the server. Bitbucket answers an
			// empty group with "Reviewer groups must contain 1 or more
			// reviewer(s)", which is true and says nothing about how to fix it
			// -- and before --users existed there was no way to. Ahead of the
			// dry-run branch on purpose: a preview that predicts a create the
			// command cannot perform is the thing #479 was about.
			if len(usersFlag) == 0 {
				return apperrors.New(apperrors.KindValidation,
					"a reviewer group needs at least one member: name them with --users, because Bitbucket refuses to create an empty group", nil)
			}

			cfg, client, err := d.LoadConfigAndClient()
			if err != nil {
				return err
			}

			service := reviewerservice.NewService(client)
			name := args[0]

			if repositorySelector != "" {
				pk, slug, err := reposel.Resolve(repositorySelector, cfg)
				if err != nil {
					return err
				}

				if d.DryRunEnabled() {
					if err := preflight.RepoPermission(cmd.Context(), d.PermissionChecker, client, pk, slug, openapi.RepoAdmin); err != nil {
						return err
					}

					groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
					if err != nil {
						return err
					}

					predicted := "create"
					reason := "reviewer group will be created"
					var blocking []string
					// Against the repository's own groups only. Its listing
					// carries the project's as well, and a name the project
					// holds is free in the repository: Bitbucket creates the
					// repository's group beside the project's one.
					if reviewerGroupExistsByName(ownReviewerGroups(groups), name) {
						predicted = "conflict"
						reason = fmt.Sprintf("reviewer group with name %q already exists", name)
						blocking = []string{"reviewer group already exists"}
					}

					preview := dryrunpreview.New(dryrunpreview.Item{
						Intent:          "reviewer-group.create",
						Target:          map[string]any{"repository": fmt.Sprintf("%s/%s", pk, slug), "name": name},
						Action:          "create",
						PredictedAction: predicted,
						Tier:            dryrunpreview.TierPreconditionsChecked,
						Reason:          reason,
						BlockingReasons: blocking,
					})
					return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
				}

				group, err := service.CreateRepositoryReviewerGroup(cmd.Context(), pk, slug, name, descriptionFlag, usersFlag)
				if err != nil {
					return err
				}
				if d.JSONEnabled() {
					return d.WriteJSON(cmd.OutOrStdout(), groupFrom(group))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s for repository %s\n", style.Success.Render("Created reviewer group"), style.Resource.Render(name), style.Resource.Render(pk+"/"+slug))
				return nil
			}

			if projectKey == "" {
				projectKey = cfg.ProjectKey
			}
			if projectKey == "" {
				return apperrors.New(apperrors.KindValidation, "project key is required (use --project or --repo)", nil)
			}

			if d.DryRunEnabled() {
				if err := preflight.ProjectAdmin(cmd.Context(), d.PermissionChecker, client, projectKey); err != nil {
					return err
				}

				groups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
				if err != nil {
					return err
				}

				predicted := "create"
				reason := "reviewer group will be created"
				var blocking []string
				if reviewerGroupExistsByName(groups, name) {
					predicted = "conflict"
					reason = fmt.Sprintf("reviewer group with name %q already exists", name)
					blocking = []string{"reviewer group already exists"}
				}

				preview := dryrunpreview.New(dryrunpreview.Item{
					Intent:          "reviewer-group.create",
					Target:          map[string]any{"project": projectKey, "name": name},
					Action:          "create",
					PredictedAction: predicted,
					Tier:            dryrunpreview.TierPreconditionsChecked,
					Reason:          reason,
					BlockingReasons: blocking,
				})
				return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
			}

			group, err := service.CreateProjectReviewerGroup(cmd.Context(), projectKey, name, descriptionFlag, usersFlag)
			if err != nil {
				return err
			}
			if d.JSONEnabled() {
				return d.WriteJSON(cmd.OutOrStdout(), groupFrom(group))
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s for project %s\n", style.Success.Render("Created reviewer group"), style.Resource.Render(name), projectKey)
			return nil
		},
	}
	createCmd.Flags().StringVar(&descriptionFlag, "description", "", "Description of the reviewer group")
	createCmd.Flags().StringSliceVar(&usersFlag, "users", nil, "Members by username (repeatable or comma-separated); required, because Bitbucket refuses a reviewer group with no members")
	reviewerGroupCmd.AddCommand(createCmd)

	updateCmd := &cobra.Command{
		Use:   "update <reviewer-group-id>",
		Short: "Update a reviewer group",
		Example: `  # Replace the members of a group
  bb reviewer-group update 4 --repo PROJ/repo --users alice,bob,carol

  # Rename it, keeping the members
  bb reviewer-group update 4 --repo PROJ/repo --name platform-team`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if projectKey != "" && repositorySelector != "" {
				return apperrors.New(apperrors.KindValidation, "cannot specify both --project and --repo", nil)
			}

			cfg, client, err := d.LoadConfigAndClient()
			if err != nil {
				return err
			}

			service := reviewerservice.NewService(client)
			id := args[0]

			if repositorySelector != "" {
				pk, slug, err := reposel.Resolve(repositorySelector, cfg)
				if err != nil {
					return err
				}

				if d.DryRunEnabled() {
					if err := preflight.RepoPermission(cmd.Context(), d.PermissionChecker, client, pk, slug, openapi.RepoAdmin); err != nil {
						return err
					}

					groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
					if err != nil {
						return err
					}

					predicted := "blocked"
					reason := "reviewer group not found"
					blocking := []string{"reviewer group not found"}
					if existing, found := findReviewerGroup(groups, id); found {
						blocking = nil
						predicted = "update"
						reason = "reviewer group will be updated"
						nameMatch := nameFlag == "" || (existing.Name != nil && *existing.Name == nameFlag)
						descMatch := descriptionFlag == "" || (existing.Description != nil && *existing.Description == descriptionFlag)
						if nameMatch && descMatch {
							predicted = "no-op"
							reason = "reviewer group configuration already matches requested update"
						}
					}

					preview := dryrunpreview.New(dryrunpreview.Item{
						Intent:          "reviewer-group.update",
						Target:          map[string]any{"repository": fmt.Sprintf("%s/%s", pk, slug), "id": id},
						Action:          "update",
						PredictedAction: predicted,
						Tier:            dryrunpreview.TierPreconditionsChecked,
						Reason:          reason,
						BlockingReasons: blocking,
						// The one refusal predicted here is a group that is not
						// there: not_found from resolveReviewerGroupID for a
						// name, and Bitbucket's 404 for an id.
						Fails: apperrors.KindNotFound,
					})
					return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
				}

				// Same id-or-name resolution as delete and users: the endpoint
				// takes a numeric id, every flag around it takes a name, and
				// passing the name through came back as a transient decode
				// error for a group named perfectly well.
				groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
				if err != nil {
					return err
				}
				resolvedID, err := resolveReviewerGroupID(groups, id)
				if err != nil {
					return err
				}

				group, err := service.UpdateRepositoryReviewerGroup(cmd.Context(), pk, slug, resolvedID, nameFlag, descriptionFlag, usersFlag)
				if err != nil {
					return err
				}
				if d.JSONEnabled() {
					return d.WriteJSON(cmd.OutOrStdout(), groupFrom(group))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s for repository %s\n", style.Updated.Render("Updated reviewer group"), style.Resource.Render(id), style.Resource.Render(pk+"/"+slug))
				return nil
			}

			if projectKey == "" {
				projectKey = cfg.ProjectKey
			}
			if projectKey == "" {
				return apperrors.New(apperrors.KindValidation, "project key is required (use --project or --repo)", nil)
			}

			if d.DryRunEnabled() {
				if err := preflight.ProjectAdmin(cmd.Context(), d.PermissionChecker, client, projectKey); err != nil {
					return err
				}

				groups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
				if err != nil {
					return err
				}

				predicted := "blocked"
				reason := "reviewer group not found"
				blocking := []string{"reviewer group not found"}
				if existing, found := findReviewerGroup(groups, id); found {
					blocking = nil
					predicted = "update"
					reason = "reviewer group will be updated"
					nameMatch := nameFlag == "" || (existing.Name != nil && *existing.Name == nameFlag)
					descMatch := descriptionFlag == "" || (existing.Description != nil && *existing.Description == descriptionFlag)
					if nameMatch && descMatch {
						predicted = "no-op"
						reason = "reviewer group configuration already matches requested update"
					}
				}

				preview := dryrunpreview.New(dryrunpreview.Item{
					Intent:          "reviewer-group.update",
					Target:          map[string]any{"project": projectKey, "id": id},
					Action:          "update",
					PredictedAction: predicted,
					Tier:            dryrunpreview.TierPreconditionsChecked,
					Reason:          reason,
					BlockingReasons: blocking,
					// As for a repository's group: a missing one is not_found.
					Fails: apperrors.KindNotFound,
				})
				return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
			}

			projectGroups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
			if err != nil {
				return err
			}
			resolvedProjectID, err := resolveReviewerGroupID(projectGroups, id)
			if err != nil {
				return err
			}

			group, err := service.UpdateProjectReviewerGroup(cmd.Context(), projectKey, resolvedProjectID, nameFlag, descriptionFlag, usersFlag)
			if err != nil {
				return err
			}
			if d.JSONEnabled() {
				return d.WriteJSON(cmd.OutOrStdout(), groupFrom(group))
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s for project %s\n", style.Updated.Render("Updated reviewer group"), style.Resource.Render(id), projectKey)
			return nil
		},
	}
	updateCmd.Flags().StringVar(&nameFlag, "name", "", "New name of the reviewer group")
	updateCmd.Flags().StringVar(&descriptionFlag, "description", "", "New description of the reviewer group")
	updateCmd.Flags().StringSliceVar(&usersFlag, "users", nil, "Replace the members with these usernames (repeatable or comma-separated); omit to keep the current members")
	reviewerGroupCmd.AddCommand(updateCmd)

	deleteCmd := &cobra.Command{
		Use:   "delete <reviewer-group-id>",
		Short: "Delete a reviewer group",
		Example: `  # By the id bb reviewer-group list prints
  bb reviewer-group delete 4 --repo PROJ/repo`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if projectKey != "" && repositorySelector != "" {
				return apperrors.New(apperrors.KindValidation, "cannot specify both --project and --repo", nil)
			}

			cfg, client, err := d.LoadConfigAndClient()
			if err != nil {
				return err
			}

			service := reviewerservice.NewService(client)
			id := args[0]

			if repositorySelector != "" {
				pk, slug, err := reposel.Resolve(repositorySelector, cfg)
				if err != nil {
					return err
				}

				if d.DryRunEnabled() {
					if err := preflight.RepoPermission(cmd.Context(), d.PermissionChecker, client, pk, slug, openapi.RepoAdmin); err != nil {
						return err
					}

					groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
					if err != nil {
						return err
					}

					// A number no group answers to by name is passed through
					// as an id, so it is looked for among the groups too: an
					// unknown one is a 404 like an unknown name.
					predicted := "blocked"
					reason := "reviewer group not found"
					if resolved, err := resolveReviewerGroupID(groups, id); err == nil && reviewerGroupExistsByID(groups, resolved) {
						predicted = "delete"
						reason = "reviewer group will be deleted"
					}

					preview := dryrunpreview.New(dryrunpreview.Item{
						Intent:          "reviewer-group.delete",
						Target:          map[string]any{"repository": fmt.Sprintf("%s/%s", pk, slug), "id": id},
						Action:          "delete",
						PredictedAction: predicted,
						Tier:            dryrunpreview.TierPreconditionsChecked,
						Reason:          reason,
						// Deleting what is not there is refused with a 404.
						Fails: apperrors.KindNotFound,
					})
					return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
				}

				groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
				if err != nil {
					return err
				}
				resolvedID, err := resolveReviewerGroupID(groups, id)
				if err != nil {
					return err
				}

				if err := service.DeleteRepositoryReviewerGroup(cmd.Context(), pk, slug, resolvedID); err != nil {
					return err
				}
				if d.JSONEnabled() {
					return d.WriteJSON(cmd.OutOrStdout(), Deletion{Status: result.OK(), ID: id})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s for repository %s\n", style.Deleted.Render("Deleted reviewer group"), style.Resource.Render(id), style.Resource.Render(pk+"/"+slug))
				return nil
			}

			if projectKey == "" {
				projectKey = cfg.ProjectKey
			}
			if projectKey == "" {
				return apperrors.New(apperrors.KindValidation, "project key is required (use --project or --repo)", nil)
			}

			if d.DryRunEnabled() {
				if err := preflight.ProjectAdmin(cmd.Context(), d.PermissionChecker, client, projectKey); err != nil {
					return err
				}

				groups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
				if err != nil {
					return err
				}

				predicted := "blocked"
				reason := "reviewer group not found"
				if reviewerGroupExistsByID(groups, id) {
					predicted = "delete"
					reason = "reviewer group will be deleted"
				}

				preview := dryrunpreview.New(dryrunpreview.Item{
					Intent:          "reviewer-group.delete",
					Target:          map[string]any{"project": projectKey, "id": id},
					Action:          "delete",
					PredictedAction: predicted,
					Tier:            dryrunpreview.TierPreconditionsChecked,
					Reason:          reason,
					// Deleting what is not there is refused with a 404.
					Fails: apperrors.KindNotFound,
				})
				return dryrunpreview.Write(cmd.OutOrStdout(), d.JSONEnabled(), preview)
			}

			projectGroups, err := service.ListProjectReviewerGroups(cmd.Context(), projectKey)
			if err != nil {
				return err
			}
			resolvedProjectID, err := resolveReviewerGroupID(projectGroups, id)
			if err != nil {
				return err
			}

			if err := service.DeleteProjectReviewerGroup(cmd.Context(), projectKey, resolvedProjectID); err != nil {
				return err
			}
			if d.JSONEnabled() {
				return d.WriteJSON(cmd.OutOrStdout(), Deletion{Status: result.OK(), ID: id})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s for project %s\n", style.Deleted.Render("Deleted reviewer group"), style.Resource.Render(id), projectKey)
			return nil
		},
	}
	reviewerGroupCmd.AddCommand(deleteCmd)

	usersCmd := &cobra.Command{
		Use:   "users <reviewer-group-id>",
		Short: "List the members of a repository reviewer group who can see the repository",
		Example: `  # The members of a group who can see the repository
  bb reviewer-group users 4 --repo PROJ/repo`,
		Long: "List the members of a repository reviewer group who can see the repository.\n\n" +
			"Bitbucket leaves out a member without access to the repository, whom it still keeps in the group. " +
			"bb reviewer-group list names every member.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if projectKey != "" {
				return apperrors.New(apperrors.KindValidation, "users command is only supported at repository scope (use --repo instead of --project)", nil)
			}

			cfg, client, err := d.LoadConfigAndClient()
			if err != nil {
				return err
			}

			service := reviewerservice.NewService(client)
			id := args[0]

			pk, slug, err := reposel.Resolve(repositorySelector, cfg)
			if err != nil {
				return err
			}

			// The endpoint takes a numeric id, and every other reviewer-group
			// flag takes a name. Passing the name through sent it where the id
			// belongs, and the failure came back as a transient decode error --
			// the same defect delete had.
			groups, err := service.ListRepositoryReviewerGroups(cmd.Context(), pk, slug)
			if err != nil {
				return err
			}
			resolvedID, err := resolveReviewerGroupID(groups, id)
			if err != nil {
				return err
			}

			users, err := service.ListRepositoryReviewerGroupUsers(cmd.Context(), pk, slug, resolvedID)
			if err != nil {
				return err
			}

			if d.JSONEnabled() {
				return d.WriteJSON(cmd.OutOrStdout(), Users{Users: result.RestUsersFrom(users)})
			}

			printUsers(cmd, users)
			return nil
		},
	}
	reviewerGroupCmd.AddCommand(usersCmd)

	return reviewerGroupCmd
}

func printReviewerGroups(cmd *cobra.Command, groups []openapigenerated.RestReviewerGroup) {
	if len(groups) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), style.Empty.Render("No reviewer groups found"))
		return
	}
	rows := make([][]string, len(groups))
	for i, g := range groups {
		idStr := ""
		if g.Id != nil {
			idStr = fmt.Sprintf("%d", *g.Id)
		}
		name := ""
		if g.Name != nil {
			name = *g.Name
		}
		desc := ""
		if g.Description != nil {
			desc = *g.Description
		}
		rows[i] = []string{style.Secondary.Render(idStr), style.Resource.Render(name), desc}
	}
	style.WriteTable(cmd.OutOrStdout(), rows)
}

func printUsers(cmd *cobra.Command, users []openapigenerated.RestApplicationUser) {
	if len(users) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), style.Empty.Render("No users found"))
		return
	}
	rows := make([][]string, len(users))
	for i, u := range users {
		name := ""
		if u.Name != nil {
			name = *u.Name
		}
		displayName := ""
		if u.DisplayName != nil {
			displayName = *u.DisplayName
		}
		email := ""
		if u.EmailAddress != nil {
			email = *u.EmailAddress
		}
		activeStr := "active"
		if u.Active != nil && !*u.Active {
			activeStr = "inactive"
		}
		rows[i] = []string{style.Resource.Render(name), displayName, email, activeStr}
	}
	style.WriteTable(cmd.OutOrStdout(), rows)
}

// ownReviewerGroups is a repository's listing without the groups it inherits
// from its project, which Bitbucket lists beside the repository's own.
func ownReviewerGroups(groups []openapigenerated.RestReviewerGroup) []openapigenerated.RestReviewerGroup {
	own := make([]openapigenerated.RestReviewerGroup, 0, len(groups))
	for _, group := range groups {
		if group.Scope != nil && inherited.FromProject(string(group.Scope.Type)) {
			continue
		}
		own = append(own, group)
	}

	return own
}

func reviewerGroupExistsByName(groups []openapigenerated.RestReviewerGroup, name string) bool {
	for _, g := range groups {
		if g.Name != nil && strings.EqualFold(*g.Name, name) {
			return true
		}
	}
	return false
}

// resolveReviewerGroupID turns the argument the caller typed into the numeric
// id the delete endpoint takes.
//
// Every other reviewer-group flag accepts a name, and delete accepted one too
// -- and then sent it where an id belongs. Bitbucket answered with a body the
// generated client could not decode, which surfaced as
// "transient: ... unexpected end of JSON input" and exit 10: a message telling
// the caller to retry something that could never work, for a group they had
// named perfectly well.
func resolveReviewerGroupID(groups []openapigenerated.RestReviewerGroup, argument string) (string, error) {
	trimmed := strings.TrimSpace(argument)
	if trimmed == "" {
		return "", apperrors.New(apperrors.KindValidation, "reviewer group id or name is required", nil)
	}

	// The name is tried first, and a numeric argument is only read as an id
	// when no group answers to it.
	//
	// The other order looks natural and is wrong: nothing stops a team calling
	// a group "42", and treating every run of digits as an id would send them
	// to whichever group happens to hold that id, or to a not-found for a group
	// sitting right there in the listing. An exact name match is evidence; a
	// string of digits is a guess.
	for _, group := range groups {
		if group.Name != nil && strings.EqualFold(strings.TrimSpace(*group.Name), trimmed) && group.Id != nil {
			return strconv.FormatInt(*group.Id, 10), nil
		}
	}

	// No group by that name. A number is then an id, and is passed through so
	// that one which is not in the listing still reaches the server and gets
	// its own 404 rather than a message invented here.
	if _, err := strconv.Atoi(trimmed); err == nil {
		return trimmed, nil
	}

	return "", apperrors.New(apperrors.KindNotFound,
		"no reviewer group named "+trimmed, nil)
}

// findReviewerGroup answers the question a dry run has to ask -- is there a
// group this argument names -- through the resolver the executing path uses.
//
// Asking it any other way is how the two came apart: the dry runs looked the
// argument up as a numeric id only, so `reviewer-group update qa-team
// --dry-run` predicted "blocked: reviewer group not found" and the project
// scoped `reviewer-group delete qa-team --dry-run` predicted a no-op, while
// both commands without --dry-run resolved the name and did the work. A
// preview that contradicts the run is worse than no preview. Deriving it from
// resolveReviewerGroupID means they cannot disagree again.
func findReviewerGroup(groups []openapigenerated.RestReviewerGroup, argument string) (openapigenerated.RestReviewerGroup, bool) {
	resolvedID, err := resolveReviewerGroupID(groups, argument)
	if err != nil {
		return openapigenerated.RestReviewerGroup{}, false
	}

	return findReviewerGroupByID(groups, resolvedID)
}

func reviewerGroupExistsByID(groups []openapigenerated.RestReviewerGroup, id string) bool {
	_, found := findReviewerGroup(groups, id)
	return found
}

func findReviewerGroupByID(groups []openapigenerated.RestReviewerGroup, id string) (openapigenerated.RestReviewerGroup, bool) {
	trimmedID := strings.TrimSpace(id)
	for _, g := range groups {
		if g.Id != nil && fmt.Sprintf("%d", *g.Id) == trimmedID {
			return g, true
		}
	}
	return openapigenerated.RestReviewerGroup{}, false
}
