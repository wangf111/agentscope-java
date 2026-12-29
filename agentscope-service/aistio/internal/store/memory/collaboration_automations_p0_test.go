package memory

import (
	"context"
	"errors"
	"testing"

	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func TestCreateAutomationAllowsSameNameAcrossUsersAndRejectsSameUser(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, store.Config{})
	if err != nil {
		t.Fatal(err)
	}

	a1 := &controlmodel.Automation{
		Tenant:      "default",
		Namespace:   "default",
		Name:        "例行任务",
		TriggerType: "cron",
		ActionType:  "chat_turn",
		CreatedBy:   controlmodel.Actor{Type: controlmodel.ActorHuman, Ref: "user-admin"},
	}
	if _, err := st.Collaboration().CreateAutomation(ctx, a1); err != nil {
		t.Fatalf("first user create failed: %v", err)
	}

	a2 := &controlmodel.Automation{
		Tenant:      "default",
		Namespace:   "default",
		Name:        "例行任务",
		TriggerType: "cron",
		ActionType:  "chat_turn",
		CreatedBy:   controlmodel.Actor{Type: controlmodel.ActorHuman, Ref: "user-staff"},
	}
	if _, err := st.Collaboration().CreateAutomation(ctx, a2); err != nil {
		t.Fatalf("second user create with same name should succeed, got: %v", err)
	}

	dup := &controlmodel.Automation{
		Tenant:      "default",
		Namespace:   "default",
		Name:        "例行任务",
		TriggerType: "cron",
		ActionType:  "chat_turn",
		CreatedBy:   controlmodel.Actor{Type: controlmodel.ActorHuman, Ref: "user-staff"},
	}
	if _, err := st.Collaboration().CreateAutomation(ctx, dup); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("same user duplicate name should return ErrConflict, got: %v", err)
	}
}
