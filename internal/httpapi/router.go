// Package httpapi 定义 HTTP 服务的路由与处理器。
package httpapi

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/utils"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/access"
	"transcraft/internal/auth"
	"transcraft/internal/migration"
	"transcraft/internal/store"
	"transcraft/internal/translation"
	"transcraft/internal/vcs"
)

// Deps 聚合处理器运行所需的下游依赖。
type Deps struct {
	DB           *gorm.DB
	Redis        *redis.Client
	Users        store.UserStore
	Admin        store.AdminStore
	Projects     store.ProjectStore
	Parts        store.PartStore
	Trans        *translation.Engine
	VCS          *vcs.PartSyncer
	Migrations   *migration.Migrator
	Access       access.Checker
	Auth         *auth.Authenticator
	Mailer       auth.Mailer
	PublicURL    string
	TrustedProxy bool
	ServerAddr   string
}

// NewServer 构建注册全部路由的 Hertz 服务实例。
func NewServer(address string, deps *Deps) *server.Hertz {
	if deps == nil {
		deps = &Deps{}
	}
	srv := server.Default(server.WithHostPorts(address))

	srv.GET("/ping", func(_ context.Context, c *app.RequestContext) {
		c.JSON(consts.StatusOK, utils.H{"message": "pong"})
	})

	api := srv.Group("/api")
	api.GET("/health", deps.Health)
	api.GET("/languages", deps.Languages)
	api.GET("/site/links", deps.GetSiteLinks)
	api.GET("/site/announcements", deps.GetSiteAnnouncements)

	if deps.Auth != nil {
		api.GET("/auth/register-config", deps.RegisterConfig)
		api.POST("/auth/email-code", deps.SendEmailCode)
		api.POST("/auth/register", deps.Register)
		api.POST("/auth/login", deps.Login)
		api.POST("/auth/password-reset/code", deps.SendPasswordResetCode)
		api.POST("/auth/password-reset", deps.ResetPassword)
		api.GET("/auth/github/config", deps.GitHubPublicConfig)
		api.POST("/auth/github/device/start", deps.GitHubDeviceStart)
		api.POST("/auth/github/device/poll", deps.GitHubDevicePoll)
		api.POST("/auth/github/oauth/authorize", deps.GitHubOAuthAuthorize)
		api.POST("/auth/github/oauth/callback", deps.GitHubOAuthCallback)
		api.POST("/auth/github/complete-signup", deps.GitHubCompleteSignup)

		authed := api.Group("", deps.requireAuth)
		authed.POST("/auth/logout", deps.Logout)

		if deps.Users != nil {
			authed.GET("/users/me", deps.GetMe)
			authed.PUT("/users/me", deps.UpdateMe)
			authed.POST("/users/me/password", deps.ChangePassword)
			authed.POST("/users/me/email-code", deps.SendBindEmailCode)
			authed.POST("/users/me/email", deps.BindEmail)
			authed.POST("/users/me/github/device/start", deps.StartBindGitHubDevice)
			authed.POST("/users/me/github/device/poll", deps.PollBindGitHubDevice)
			authed.POST("/users/me/github/oauth/authorize", deps.StartBindGitHubOAuth)
			authed.DELETE("/users/me/github", deps.UnbindGitHub)
			authed.GET("/users", deps.SearchUsers)
			authed.GET("/users/:username", deps.PublicProfile)
		}

		if deps.Admin != nil && deps.Users != nil {
			adminGroup := authed.Group("/admin", deps.requireAdmin)
			adminGroup.GET("/users", deps.AdminUsers)
			adminGroup.PUT("/users/:username/role", deps.UpdateUserRole)
			adminGroup.PUT("/users/:username/disabled", deps.UpdateUserDisabled)
			adminGroup.PUT("/users/:username/archived", deps.UpdateUserArchived)
			adminGroup.GET("/register-config", deps.AdminGetRegisterConfig)
			adminGroup.PUT("/register-config", deps.AdminUpdateRegisterConfig)
			adminGroup.GET("/invites", deps.ListInvites)
			adminGroup.POST("/invites", deps.CreateInvite)
			adminGroup.DELETE("/invites/:code", deps.DeleteInvite)
			adminGroup.GET("/groups", deps.ListSiteGroups)
			adminGroup.POST("/groups", deps.CreateSiteGroup)
			adminGroup.PUT("/groups/:id", deps.UpdateSiteGroup)
			adminGroup.DELETE("/groups/:id", deps.DeleteSiteGroup)
			adminGroup.PUT("/site-links", deps.UpdateSiteLinks)
			adminGroup.PUT("/announcements", deps.UpdateSiteAnnouncements)
			adminGroup.GET("/github-auth", deps.AdminGetGitHubAuth)
			adminGroup.PUT("/github-auth", deps.AdminUpdateGitHubAuth)
			if deps.Mailer != nil {
				adminGroup.GET("/smtp", deps.AdminGetSMTP)
				adminGroup.PUT("/smtp", deps.AdminUpdateSMTP)
				adminGroup.POST("/smtp/test", deps.AdminTestSMTP)
			}
			if deps.VCS != nil {
				adminGroup.GET("/git-config", deps.AdminGetGitConfig)
				adminGroup.PUT("/git-config", deps.AdminUpdateGitConfig)
			}

			if deps.Migrations != nil {
				adminGroup.POST("/migrations/weblate/probe", deps.ProbeWeblateMigration)
				adminGroup.GET("/migrations/weblate/latest", deps.LatestWeblateMigration)
				adminGroup.POST("/migrations/weblate", deps.StartWeblateMigration)
				adminGroup.GET("/migrations/weblate/:id", deps.GetWeblateMigration)
				adminGroup.POST("/migrations/weblate/:id/retry", deps.RetryWeblateMigration)
			}
		}

		if deps.Projects != nil && deps.Parts != nil && deps.Access != nil {
			authed.GET("/projects/followed", deps.ListFollowedProjects)
			authed.GET("/projects/manageable", deps.ListManageableProjects)
			authed.GET("/projects", deps.ListSiteProjects)
			authed.POST("/projects", deps.CreateProject)
			authed.GET("/projects/:id", deps.ProjectDetail)
			authed.PUT("/projects/:id", deps.UpdateProject)
			authed.DELETE("/projects/:id", deps.DeleteProject)
			authed.POST("/projects/:id/follow", deps.FollowProject)
			authed.DELETE("/projects/:id/follow", deps.UnfollowProject)
			authed.GET("/projects/:id/members", deps.ListProjectMembers)
			authed.POST("/projects/:id/members", deps.AddProjectMember)
			authed.PUT("/projects/:id/members/:username", deps.UpdateProjectMemberRole)
			authed.DELETE("/projects/:id/members/:username", deps.RemoveProjectMember)
			authed.GET("/projects/:id/groups", deps.ListProjectGroups)
			authed.POST("/projects/:id/groups", deps.CreateProjectGroup)
			authed.PUT("/projects/:id/groups/:groupId", deps.UpdateProjectGroup)
			authed.DELETE("/projects/:id/groups/:groupId", deps.DeleteProjectGroup)
			authed.GET("/projects/:id/parts/:partSlug", deps.PartDetailBySlug)
			authed.GET("/projects/:id/parts/:partSlug/languages", deps.PartLanguageProgressBySlug)

			authed.POST("/parts", deps.CreatePart)
			authed.GET("/parts/:id", deps.PartDetail)
			authed.PUT("/parts/:id", deps.UpdatePart)
			authed.DELETE("/parts/:id", deps.DeletePart)
			authed.GET("/parts/:id/languages", deps.PartLanguageProgress)
			authed.POST("/parts/:id/languages", deps.AddPartLanguage)
			authed.DELETE("/parts/:id/languages/:code", deps.RemovePartLanguage)
			authed.GET("/parts/:id/members", deps.ListPartMembers)
			authed.POST("/parts/:id/members", deps.AddPartMember)
			authed.PUT("/parts/:id/members/:username", deps.UpdatePartMemberRole)
			authed.DELETE("/parts/:id/members/:username", deps.RemovePartMember)
			authed.GET("/parts/:id/languages/:code/members", deps.ListLanguageMembers)
			authed.POST("/parts/:id/languages/:code/members", deps.AddLanguageMember)
			authed.PUT("/parts/:id/languages/:code/members/:username", deps.UpdateLanguageMemberRole)
			authed.DELETE("/parts/:id/languages/:code/members/:username", deps.RemoveLanguageMember)
		}

		if deps.Trans != nil && deps.Projects != nil && deps.Parts != nil {
			authed.GET("/projects/followed/progress", deps.FollowedProgress)
			authed.GET("/projects/:id/progress", deps.ProjectProgress)
			authed.GET("/projects/:id/languages", deps.ProjectLanguageProgress)

			authed.GET("/parts/:id/entries", deps.ListPartEntries)
			authed.POST("/parts/:id/entries/import", deps.ImportPartTranslations)
			authed.PUT("/parts/:id/entries/:key", deps.SaveTranslation)
			authed.POST("/parts/:id/entries/:key/approve", deps.ApproveEntry)
			authed.GET("/parts/:id/entries/:key/suggestions", deps.ListEntrySuggestions)
			authed.POST("/parts/:id/entries/:key/suggestions", deps.SaveEntrySuggestion)
			authed.POST("/parts/:id/entries/:key/suggestions/:suggestionId/accept", deps.AcceptEntrySuggestion)
			authed.DELETE("/parts/:id/entries/:key/suggestions/:suggestionId", deps.RejectEntrySuggestion)
		}

		if deps.VCS != nil && deps.Projects != nil && deps.Parts != nil && deps.Access != nil {
			authed.GET("/parts/:id/vcs/status", deps.PartVcsStatus)
			authed.POST("/parts/:id/vcs/pull", deps.PullPartVcs)
			authed.POST("/parts/:id/vcs/push", deps.PushPartVcs)
			authed.PUT("/parts/:id/vcs/token", deps.UpdatePartVcsToken)
			authed.PUT("/projects/:id/vcs/token", deps.UpdateProjectVcsToken)
			api.POST("/webhooks/git/:partId", deps.GitWebhook)
		}
	}

	registerWeb(srv)

	return srv
}
