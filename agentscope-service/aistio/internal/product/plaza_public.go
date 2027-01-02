package product

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) registerPlazaPublic(r gin.IRouter) {
	r.GET("/api/plaza/auth/config", s.plazaPublicAuthConfig)
	r.POST("/api/plaza/auth/register", s.plazaPublicRegister)
	r.GET("/api/plaza/auth/sso/start", s.plazaPublicSSOStart)
	r.GET("/api/plaza/auth/sso/callback", s.plazaPublicSSOCallback)
	r.POST("/api/plaza/auth/sso/complete", s.plazaPublicSSOComplete)

	p := r.Group("/api/plaza")
	p.Use(s.plazaBindActor())
	p.Use(s.plazaBotOwnershipGuard())
	{
		p.GET("/me", s.plazaPublicMe)
		p.GET("/home", s.plazaPublicHome)
		p.POST("/inbox/:kind/:refId/:action", s.plazaPublicInbox)
		p.POST("/sidebar", s.plazaPublicSidebar)
		p.GET("/listings", s.plazaPublicListings)
		p.POST("/listings", s.plazaPublicCreateListing)
		p.POST("/listings/:id/subscribe", s.plazaPublicSubscribe)
		p.POST("/listings/:id/unsubscribe", s.plazaPublicUnsubscribe)
		p.POST("/listings/:id/rating", s.plazaPublicRate)
		p.POST("/listings/:id/review", s.plazaPublicReview)
		p.GET("/reviews", s.plazaPublicReviews)
		p.GET("/templates", s.plazaPublicTemplates)
		p.POST("/bots", s.plazaPublicCreateBot)
		p.GET("/bots/:agentId", s.plazaPublicGetBot)
		p.PATCH("/bots/:agentId", s.plazaPublicPatchBot)
		p.DELETE("/bots/:agentId", s.plazaPublicDeleteBot)
		p.POST("/bots/:agentId/preference", s.plazaPublicPreference)
		p.POST("/bots/:agentId/inbox", s.plazaPublicTouchInbox)
		p.POST("/bots/:agentId/files", s.plazaPublicUploadFile)
		p.GET("/bots/:agentId/artifacts", s.plazaPublicArtifacts)
		p.GET("/bots/:agentId/artifacts/content", s.plazaPublicArtifactContent)
		p.POST("/chats/:agentId/tool-confirmation", s.plazaPublicToolConfirmation)
		p.POST("/primary", s.plazaPublicSetPrimary)
		p.POST("/folders", s.plazaPublicCreateFolder)
		p.PATCH("/folders/:id", s.plazaPublicRenameFolder)
		p.DELETE("/folders/:id", s.plazaPublicDeleteFolder)
		p.POST("/folders/:id/reorder", s.plazaPublicReorderFolder)
		p.POST("/folders/:id/items", s.plazaPublicAddFolderItem)
		p.POST("/folders/move", s.plazaPublicMoveFolderItem)
		p.GET("/groups/:id", s.plazaPublicGetGroup)
		p.POST("/groups", s.plazaPublicCreateGroup)
		p.PATCH("/groups/:id", s.plazaPublicRenameGroup)
		p.DELETE("/groups/:id", s.plazaPublicDeleteGroup)
		p.POST("/groups/:id/members", s.plazaPublicAddGroupMembers)
		p.POST("/groups/:id/messages", s.plazaPublicSendGroup)
		p.POST("/groups/:id/stop", s.plazaPublicStopGroup)
		p.POST("/groups/:id/summary", s.plazaPublicSummarizeGroup)
		p.GET("/groups/:id/rounds/:roundId/process", s.plazaPublicGroupProcess)
		p.GET("/groups/:id/stream", s.plazaPublicGroupStream)
		p.POST("/threads", s.plazaPublicCreateThread)
		p.GET("/threads/:id", s.plazaPublicGetThread)
		p.DELETE("/threads/:id", s.plazaPublicDeleteThread)
		p.GET("/handoffs", s.plazaPublicHandoffs)
		p.GET("/bots/:agentId/memory", s.plazaPublicBotMemory)
		p.PUT("/bots/:agentId/memory/toggle", s.plazaPublicBotMemoryToggle)
		p.PUT("/bots/:agentId/memory/items", s.plazaPublicBotMemoryItems)
		p.DELETE("/bots/:agentId/memory/items", s.plazaPublicBotMemoryItems)
		p.GET("/bots/:agentId/memory/versions", s.plazaPublicBotMemoryVersions)
		p.POST("/bots/:agentId/memory/rollback", s.plazaPublicBotMemoryRollback)
		p.GET("/bots/:agentId/evolution/proposals", s.plazaListEvolutionProposals)
		p.POST("/bots/:agentId/evolution/proposals", s.plazaUserMemoryGuard("proposal", s.plazaCreateEvolutionProposal))
		p.POST("/bots/:agentId/evolution/proposals/:proposalId/review", s.plazaUserMemoryGuard("review", s.plazaPublicReviewEvolution))
		p.GET("/bots/:agentId/evolution/versions", s.plazaListEvolutionVersions)
		p.POST("/bots/:agentId/evolution/rollback", s.plazaUserMemoryGuard("rollback", s.plazaRollbackEvolutionVersion))
		p.GET("/bots/:agentId/delegations", s.plazaPublicBotDelegations)
		p.POST("/delegations/:id/cancel", s.plazaPublicCancelDelegation)
		p.POST("/delegations/:id/resume", s.plazaPublicResumeDelegation)
		p.GET("/admin/enterprise-roles", s.plazaPublicListEnterpriseUsers)
		p.PUT("/admin/enterprise-roles/:userId", s.plazaPublicPutEnterpriseRoles)
		p.GET("/schedules", s.plazaPublicListSchedules)
		p.POST("/schedules", s.plazaPublicCreateSchedule)
		p.POST("/schedules/preview", s.plazaPublicPreviewSchedule)
		p.GET("/schedules/:id", s.plazaPublicGetSchedule)
		p.PATCH("/schedules/:id", s.plazaPublicPatchSchedule)
		p.PUT("/schedules/:id", s.plazaPublicPatchSchedule)
		p.DELETE("/schedules/:id", s.plazaPublicDeleteSchedule)
		p.POST("/schedules/:id/trigger", s.plazaPublicTriggerSchedule)
		p.GET("/schedules/:id/runs", s.plazaPublicScheduleRuns)
		p.GET("/credential-forms", s.plazaPublicListCredentialForms)
		p.GET("/desktop-releases", s.plazaPublicDesktopReleases)

		p.GET("/user-memory", s.plazaPublicUserMemory)
		p.PUT("/user-memory/profile", s.plazaPublicUserMemoryProfile)
		p.GET("/user-memory/facts", s.plazaPublicUserMemoryFacts)
		p.POST("/user-memory/facts", s.plazaPublicUserMemoryFacts)
		p.PATCH("/user-memory/facts/:id", s.plazaPublicUserMemoryFact)
		p.DELETE("/user-memory/facts/:id", s.plazaPublicUserMemoryFact)
		p.POST("/user-memory/facts/:id/undo", s.plazaPublicUserMemoryFactUndo)
		p.GET("/user-memory/projects", s.plazaPublicUserMemoryProjects)
		p.POST("/user-memory/projects", s.plazaPublicUserMemoryProjects)
		p.PATCH("/user-memory/projects/:id", s.plazaPublicUserMemoryProject)
		p.DELETE("/user-memory/projects/:id", s.plazaPublicUserMemoryProject)
		p.GET("/user-memory/suggestions", s.plazaPublicUserMemorySuggestions)
		p.POST("/user-memory/suggestions", s.plazaPublicUserMemorySuggestions)
		p.POST("/user-memory/suggestions/:id/accept", s.plazaPublicUserMemorySuggestionAction)
		p.POST("/user-memory/suggestions/:id/dismiss", s.plazaPublicUserMemorySuggestionAction)
		p.GET("/user-memory/recent-notices", s.plazaPublicUserMemoryNotices)
		p.POST("/user-memory/notices/dismiss", s.plazaPublicUserMemoryDismissNotices)
		p.GET("/user-memory/bot-memories", s.plazaPublicUserBotMemories)

		s.registerPlazaUserMemory(p)
		s.registerModelConfigRoutes(p)
		s.registerTokenUsage(p)
		s.registerQuotaAuditRoutes(p)
		s.registerTemplatesKBRoutes(p)
		s.registerLibraryReferencesRoutes(p)
		s.registerDingTalkBriefingRoutes(p)
		s.registerDWSAvatarRoutes(p)
		s.registerPlazaPortalLegacyUser(p)
		s.registerPlazaPortalPublic(p)
	}

	r.POST("/api/internal/plaza/bot-management/create-bot", s.plazaInternalCreateBot)
	r.POST("/api/internal/plaza/main-bot-tools/execute", s.plazaInternalMainBotToolExecute)
	r.POST("/api/internal/plaza/tool-approval/evaluate", s.plazaInternalEvaluateToolApproval)
	r.POST("/mcp/bot-comm", s.plazaBotCommMCP)
}

func (s *Server) plazaBindActor() gin.HandlerFunc {
	return func(c *gin.Context) {
		uid := currentUserID(c)
		if uid != "" {
			c.Request.Header.Set("X-Builder-Real-Actor", uid)
			q := c.Request.URL.Query()
			if q.Get("actorUserId") == "" {
				q.Set("actorUserId", uid)
				c.Request.URL.RawQuery = q.Encode()
			}
			if q.Get("userId") == "" {
				q.Set("userId", uid)
				c.Request.URL.RawQuery = q.Encode()
			}
		}
		c.Next()
	}
}

func plazaJSONBody(c *gin.Context) map[string]any {
	raw, _ := io.ReadAll(c.Request.Body)
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func plazaBearer(c *gin.Context) string {
	auth := c.GetHeader("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return ""
}

func plazaFail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"error": msg, "detail": msg})
}
