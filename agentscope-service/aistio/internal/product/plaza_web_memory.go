package product

import "github.com/gin-gonic/gin"

func (s *Server) plazaSetUserParam(c *gin.Context) {
	c.Params = append(c.Params, gin.Param{Key: "userId", Value: currentUserID(c)})
}

func (s *Server) plazaPublicBotMemory(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaGetMemory(c)
}
func (s *Server) plazaPublicBotMemoryToggle(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaToggleMemory(c)
}
func (s *Server) plazaPublicBotMemoryItems(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "DELETE" {
		s.plazaDeleteMemoryItem(c)
		return
	}
	s.plazaPutMemoryItem(c)
}
func (s *Server) plazaPublicBotMemoryVersions(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaListMemoryVersions(c)
}
func (s *Server) plazaPublicBotMemoryRollback(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaRollbackMemoryItem(c)
}
func (s *Server) plazaPublicReviewEvolution(c *gin.Context) {
	c.Params = append(c.Params, gin.Param{Key: "id", Value: c.Param("proposalId")})
	s.plazaReviewEvolutionProposal(c)
}

func (s *Server) plazaPublicUserMemory(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaGetUserMemoryBundle(c)
}
func (s *Server) plazaPublicUserMemoryProfile(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaUpdateUserMemoryProfile(c)
}
func (s *Server) plazaPublicUserMemoryFacts(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "GET" {
		s.plazaListUserMemoryFacts(c)
		return
	}
	s.plazaUpsertUserMemoryFact(c)
}
func (s *Server) plazaPublicUserMemoryFact(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "DELETE" {
		s.plazaDeleteUserMemoryFact(c)
		return
	}
	s.plazaUpdateUserMemoryFact(c)
}
func (s *Server) plazaPublicUserMemoryFactUndo(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaUndoUserMemoryFact(c)
}
func (s *Server) plazaPublicUserMemoryProjects(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "GET" {
		s.plazaListUserProjects(c)
		return
	}
	s.plazaCreateUserProject(c)
}
func (s *Server) plazaPublicUserMemoryProject(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "DELETE" {
		s.plazaDeleteUserProject(c)
		return
	}
	s.plazaUpdateUserProject(c)
}
func (s *Server) plazaPublicUserMemorySuggestions(c *gin.Context) {
	s.plazaSetUserParam(c)
	if c.Request.Method == "GET" {
		s.plazaListUserMemorySuggestions(c)
		return
	}
	s.plazaCreateUserMemorySuggestion(c)
}
func (s *Server) plazaPublicUserMemorySuggestionAction(c *gin.Context) {
	s.plazaSetUserParam(c)
	if stringsHasSuffix(c.FullPath(), "/accept") {
		s.plazaAcceptUserMemorySuggestion(c)
		return
	}
	s.plazaDismissUserMemorySuggestion(c)
}
func (s *Server) plazaPublicUserMemoryNotices(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaGetUserMemoryRecentNotices(c)
}
func (s *Server) plazaPublicUserMemoryDismissNotices(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaDismissUserMemoryNotices(c)
}
func (s *Server) plazaPublicUserBotMemories(c *gin.Context) {
	s.plazaSetUserParam(c)
	s.plazaListUserBotMemories(c)
}

func stringsHasSuffix(path, suffix string) bool {
	return len(path) >= len(suffix) && path[len(path)-len(suffix):] == suffix
}
