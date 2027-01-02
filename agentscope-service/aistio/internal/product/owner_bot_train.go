package product

import (
	"context"
	"strings"
)

var scheduleMainBotTools = map[string]struct{}{
	"list_schedules":                {},
	"create_schedule":               {},
	"update_schedule":               {},
	"set_schedule_enabled":          {},
	"trigger_schedule":              {},
	"list_schedule_runs":            {},
	"delete_schedule":               {},
	"set_schedule_delivery_targets": {},
	"deliver_schedule_briefing":     {},
	"list_schedule_delivery_logs":   {},
}

func isScheduleTool(toolName string) bool {
	_, ok := scheduleMainBotTools[strings.TrimSpace(toolName)]
	return ok
}

var ownerSelfTrainTools = map[string]struct{}{
	"get_bot_detail":                 {},
	"update_bot_rules":               {},
	"add_bot_preference":             {},
	"save_bot_persona":               {},
	"set_bot_memory_enabled":         {},
	"get_bot_memory":                 {},
	"save_bot_memory_item":           {},
	"delete_bot_memory_item":         {},
	"list_bot_memory_versions":       {},
	"rollback_bot_memory_item":       {},
	"create_bot_evolution_proposal":  {},
	"rollback_bot_evolution_version": {},
	// Category E: Scheduled automation tools (allowed for Main Bot and Private Bot owner for that own Bot)
	"list_schedules":                {},
	"create_schedule":               {},
	"update_schedule":               {},
	"set_schedule_enabled":          {},
	"trigger_schedule":              {},
	"list_schedule_runs":            {},
	"delete_schedule":               {},
	"set_schedule_delivery_targets": {},
	"deliver_schedule_briefing":     {},
	"list_schedule_delivery_logs":   {},
}

func ownerMayTrainCurrentBot(isMainBot, isBotOwner bool, toolName string) bool {
	if isMainBot {
		return true
	}
	// Any Bot session may create another Bot for the current user.
	if strings.TrimSpace(toolName) == "create_bot" {
		return true
	}
	if !isBotOwner {
		return false
	}
	_, ok := ownerSelfTrainTools[strings.TrimSpace(toolName)]
	return ok
}

func (s *Server) canManageBotPersona(ctx context.Context, userID string, isMainBot, isBotOwner bool) bool {
	if isMainBot || isBotOwner {
		return true
	}
	if s == nil || s.db == nil || s.db.Pool == nil {
		return false
	}
	roles, isPlatformAdmin, err := queryEffectiveEnterpriseRoles(ctx, s.db.Pool, userID)
	if err != nil {
		return false
	}
	if isPlatformAdmin {
		return true
	}
	for _, role := range roles {
		if role == "admin" || role == "bot_admin" {
			return true
		}
	}
	return false
}

func ownerTrainDenyReason(isBotOwner bool, toolName string) string {
	if isBotOwner && !ownerMayTrainCurrentBot(false, true, toolName) {
		return "该操作请在主 Bot 会话中进行"
	}
	if !isBotOwner {
		return "只有 Bot 主人可以调教该 Bot"
	}
	return "管理工具仅对本人的主 Bot 开放"
}
