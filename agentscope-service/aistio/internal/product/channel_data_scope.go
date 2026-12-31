package product

import (
	"fmt"
	"strings"
)

const (
	dataScopeModeShared = "shared"
	dataScopeModeCaller = "caller"
	dataScopeModeLegacy = "legacy"
)

func firstProp(props map[string]any, keys ...string) any {
	if props == nil {
		return nil
	}
	for _, key := range keys {
		if value, ok := props[key]; ok && value != nil {
			return value
		}
	}
	return nil
}

func normalizeDataScopeMode(props map[string]any, isCreate bool) string {
	raw := strings.ToLower(strings.TrimSpace(fmt.Sprint(firstProp(props, "dataScopeMode", "data_scope_mode"))))
	switch raw {
	case dataScopeModeShared, dataScopeModeCaller:
		return raw
	}
	if isCreate {
		return dataScopeModeCaller
	}
	return dataScopeModeLegacy
}

func channelDataScopeMode(props map[string]any) string {
	return normalizeDataScopeMode(props, false)
}

func allowUnboundChat(mode string, props map[string]any, isGroup bool) bool {
	switch mode {
	case dataScopeModeShared:
		return true
	case dataScopeModeCaller:
		return false
	default:
		if isGroup {
			return boolProp(props, "allowUnboundGroup", "allow_unbound_group")
		}
		return boolProp(props, "allowUnboundDm", "allow_unbound_dm")
	}
}

func callerModeRequiresBind(mode, callerUID string) bool {
	return mode == dataScopeModeCaller && strings.TrimSpace(callerUID) == ""
}

func personalOwnerForScope(mode, botOwner, caller string) string {
	botOwner = strings.TrimSpace(botOwner)
	caller = strings.TrimSpace(caller)
	switch mode {
	case dataScopeModeShared:
		return ""
	case dataScopeModeCaller:
		if isValidHumanCaller(caller) {
			return caller
		}
		return ""
	default:
		if caller == "" || caller == botOwner {
			return botOwner
		}
		return ""
	}
}

func publishedChannelMode(mode string) bool {
	return mode == dataScopeModeShared || mode == dataScopeModeCaller
}

func channelIDFromExternalKey(ext string) string {
	ext = strings.TrimSpace(ext)
	switch {
	case strings.HasPrefix(ext, "verified-channel:"):
		parts := strings.Split(ext, ":")
		if len(parts) >= 2 {
			return strings.TrimSpace(parts[1])
		}
	case strings.HasPrefix(ext, "unbound-channel:"):
		parts := strings.Split(ext, ":")
		if len(parts) >= 2 {
			return strings.TrimSpace(parts[1])
		}
	case strings.HasPrefix(ext, "channel:"):
		parts := strings.Split(ext, ":")
		if len(parts) >= 2 {
			return strings.TrimSpace(parts[1])
		}
	}
	return ""
}
