package product

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDWSGroupRobotIntakeRejectsMissingSchedulerURL(t *testing.T) {
	t.Setenv("AISTIO_DWS_GROUP_INTAKE_CHANNEL_ID", "ch-1")
	t.Setenv("AISTIO_DWS_GROUP_INTAKE_CONVERSATION_ID", "conv-1")
	t.Setenv("AISTIO_DWS_GROUP_INTAKE_BOT_NAME", "Bot")
	t.Setenv("BUILDER_SCHEDULER_URL", "")
	if _, ok := loadDWSGroupRobotIntakeConfig(); ok {
		t.Fatal("expected DWS group intake to stay disabled when BUILDER_SCHEDULER_URL is unset")
	}
	err := postDWSGroupRobotPayload(context.Background(), dwsGroupRobotIntakeConfig{}, dwsGroupRobotPayload{Text: "hi"})
	if err == nil {
		t.Fatal("expected postDWSGroupRobotPayload to reject missing scheduler URL")
	}
}

func TestPlazaSSORequiresExplicitPublicBaseWhenEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("OAUTH2_UMS_CLIENT_ID", "cid")
	t.Setenv("OAUTH2_UMS_CLIENT_SECRET", "csec")
	t.Setenv("BOT_PUBLIC_BASE", "")

	s := &Server{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/plaza/auth/sso/start", nil)
	s.plazaPublicSSOStart(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when BOT_PUBLIC_BASE unset, got %d", w.Code)
	}
}

func TestInternalBaseURLHasNo8080Fallback(t *testing.T) {
	t.Setenv("AISTIO_INTERNAL_BASE_URL", "")
	s := &Server{}
	if got := s.internalBaseURL(); got != "" {
		t.Fatalf("expected empty internalBaseURL without config, got %q", got)
	}
	t.Setenv("AISTIO_INTERNAL_BASE_URL", "http://control:8081/")
	if got := s.internalBaseURL(); got != "http://control:8081" {
		t.Fatalf("expected explicit internalBaseURL, got %q", got)
	}
}
