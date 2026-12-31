package product

import "strings"

var ownerSelfTrainTools = map[string]struct{}{
	"get_bot_detail":                 {},
	"update_bot_rules":               {},
	"add_bot_preference":             {},
	"set_bot_memory_enabled":         {},
	"get_bot_memory":                 {},
	"save_bot_memory_item":           {},
	"delete_bot_memory_item":         {},
	"list_bot_memory_versions":       {},
	"rollback_bot_memory_item":       {},
	"create_bot_evolution_proposal":  {},
	"rollback_bot_evolution_version": {},
}

func ownerMayTrainCurrentBot(isMainBot, isBotOwner bool, toolName string) bool {
	if isMainBot {
		return true
	}
	if !isBotOwner {
		return false
	}
	_, ok := ownerSelfTrainTools[strings.TrimSpace(toolName)]
	return ok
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
