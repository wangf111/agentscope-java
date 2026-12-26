// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const auditRedactedPlaceholder = "[REDACTED]"

var (
	auditBearerPattern = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-+/=]{6,}`)
	auditSKKeyPattern  = regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`)
)

// nonSensitiveTokenCountKeys are numeric token counter fields that must NOT be
// misclassified as secret auth tokens.
var nonSensitiveTokenCountKeys = map[string]bool{
	"limittokens":     true,
	"usedtokens":      true,
	"totaltokens":     true,
	"inputtokens":     true,
	"outputtokens":    true,
	"maxtokens":       true,
	"maxtokenslimit":  true,
	"cachedtokens":    true,
	"reasoningtokens": true,
	"prompttokens":    true,
	"completiontokens": true,
}

var sensitiveAuditKeyTokens = []string{
	"apikey",
	"secret",
	"appsecret",
	"clientsecret",
	"password",
	"passwd",
	"authorization",
	"cookie",
	"privatekey",
	"ciphertext",
	"credential",
	"accesskey",
	"secretkey",
	"signingkey",
}

func normalizeAuditKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	k = strings.ReplaceAll(k, "_", "")
	k = strings.ReplaceAll(k, "-", "")
	return k
}

func isSensitiveAuditKey(k string, val any) bool {
	nk := normalizeAuditKey(k)
	if nk == "" {
		return false
	}
	// Boolean status indicators such as apiKeyConfigured or hasSecret are safe.
	if _, isBool := val.(bool); isBool {
		if strings.HasSuffix(nk, "configured") || strings.HasSuffix(nk, "present") ||
			strings.HasSuffix(nk, "exists") || strings.HasPrefix(nk, "has") {
			return false
		}
	}
	// Mask display strings such as apiKeyMask are already masked previews.
	if nk == "apikeymask" || nk == "secretmask" {
		return false
	}
	if nonSensitiveTokenCountKeys[nk] {
		return false
	}
	if nk == "token" || strings.Contains(nk, "token") {
		return true
	}
	for _, pat := range sensitiveAuditKeyTokens {
		if strings.Contains(nk, pat) {
			return true
		}
	}
	return false
}

func sanitizeAuditString(s string) string {
	if s == "" {
		return s
	}
	out := auditBearerPattern.ReplaceAllString(s, "Bearer "+auditRedactedPlaceholder)
	out = auditSKKeyPattern.ReplaceAllString(out, "sk-"+auditRedactedPlaceholder)
	return out
}

// SanitizeAuditValue recursively strips secrets and sensitive keys from any
// audit summary payload before persistence.
func SanitizeAuditValue(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return sanitizeAuditString(x)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveAuditKey(k, val) {
				out[k] = auditRedactedPlaceholder
				continue
			}
			out[k] = SanitizeAuditValue(val)
		}
		return out
	case gin.H:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveAuditKey(k, val) {
				out[k] = auditRedactedPlaceholder
				continue
			}
			out[k] = SanitizeAuditValue(val)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveAuditKey(k, val) {
				out[k] = auditRedactedPlaceholder
				continue
			}
			out[k] = sanitizeAuditString(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = SanitizeAuditValue(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = sanitizeAuditString(item)
		}
		return out
	default:
		// Normalize arbitrary structs or typed slices via JSON round-trip.
		raw, err := json.Marshal(x)
		if err != nil {
			return sanitizeAuditString("")
		}
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return map[string]any{}
		}
		return SanitizeAuditValue(generic)
	}
}

// ResolveAuditActorIDWithToken returns X-Builder-Real-Actor ONLY when the
// request also carries a matching X-Builder-Internal-Token (verified via
// constant-time comparison). Otherwise it ignores X-Builder-Real-Actor and
// falls back to fallbackUserID to prevent external spoofing.
func ResolveAuditActorIDWithToken(c *gin.Context, internalToken, fallbackUserID string) string {
	fallback := strings.TrimSpace(fallbackUserID)
	if c == nil {
		return fallback
	}
	realActor := strings.TrimSpace(c.GetHeader("X-Builder-Real-Actor"))
	if realActor != "" {
		expected := strings.TrimSpace(internalToken)
		provided := strings.TrimSpace(c.GetHeader("X-Builder-Internal-Token"))
		if expected != "" && len(provided) == len(expected) &&
			subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1 {
			return realActor
		}
	}
	return fallback
}

// ResolveAuditActorID resolves the verified actor user ID for audit logging.
func (s *Server) ResolveAuditActorID(c *gin.Context, fallbackUserID string) string {
	internalToken := ""
	if s != nil {
		internalToken = s.cfg.InternalToken
	}
	return ResolveAuditActorIDWithToken(c, internalToken, fallbackUserID)
}

// AdminAuditEntry represents one administrative or security audit event.
type AdminAuditEntry struct {
	ID              string
	ActorUserID     string
	ActorEmployeeNo string
	ActorName       string
	ActorRoles      string
	Action          string
	TargetType      string
	TargetID        string
	Summary         any
	Status          string // success | denied | blocked | failed
	Source          string // web | api | dingtalk | scheduled | deployment | system
	IPOrChannel     string
	DedupKey        string
}

// RecordAdminAudit sanitizes, enriches, and persists an audit log entry.
// Failures are logged as warnings so audit writes never disrupt primary flows,
// while the error is returned for callers/tests that want to assert persistence.
func (s *Server) RecordAdminAudit(ctx context.Context, entry AdminAuditEntry) error {
	if s == nil || s.db == nil || s.db.Pool == nil {
		return nil
	}
	if !s.pgTableExists(ctx, "cp.admin_audit_logs") {
		return nil
	}
	id := strings.TrimSpace(entry.ID)
	if id == "" {
		id = "aud_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	action := strings.TrimSpace(entry.Action)
	if action == "" {
		action = "unknown"
	}
	status := strings.TrimSpace(entry.Status)
	switch status {
	case "success", "denied", "blocked", "failed":
	default:
		status = "success"
	}

	actorID := strings.TrimSpace(entry.ActorUserID)
	empNo := strings.TrimSpace(entry.ActorEmployeeNo)
	actorName := strings.TrimSpace(entry.ActorName)
	actorRoles := strings.TrimSpace(entry.ActorRoles)

	if actorID != "" && (empNo == "" || actorName == "" || actorRoles == "") {
		if s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
			var pEmp, pName string
			if err := s.db.Pool.QueryRow(ctx,
				`SELECT COALESCE(employee_no, ''), COALESCE(display_name, '')
				   FROM cp.enterprise_user_profiles
				  WHERE user_id = $1`, actorID,
			).Scan(&pEmp, &pName); err == nil {
				if empNo == "" {
					empNo = strings.TrimSpace(pEmp)
				}
				if actorName == "" {
					actorName = strings.TrimSpace(pName)
				}
			}
		}
		if actorName == "" && s.pgTableExists(ctx, "cp.users") {
			var uname string
			if err := s.db.Pool.QueryRow(ctx,
				`SELECT COALESCE(username, '') FROM cp.users WHERE user_id = $1`, actorID,
			).Scan(&uname); err == nil {
				actorName = strings.TrimSpace(uname)
			}
		}
		if actorRoles == "" {
			if roles, _, err := queryEffectiveEnterpriseRoles(ctx, s.db.Pool, actorID); err == nil && len(roles) > 0 {
				actorRoles = strings.Join(roles, ",")
			}
		}
	}

	sanitized := SanitizeAuditValue(entry.Summary)
	if sanitized == nil {
		sanitized = map[string]any{}
	}
	summaryBytes, err := json.Marshal(sanitized)
	if err != nil || len(summaryBytes) == 0 || string(summaryBytes) == "null" {
		summaryBytes = []byte("{}")
	}

	var dedupPtr *string
	if dk := strings.TrimSpace(entry.DedupKey); dk != "" {
		dedupPtr = &dk
	}

	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.admin_audit_logs (
		    id, actor_user_id, actor_employee_no, actor_name, actor_roles,
		    action, target_type, target_id, summary_json, status,
		    source, ip_or_channel, dedup_key
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13)
		ON CONFLICT (dedup_key) WHERE dedup_key IS NOT NULL AND dedup_key <> '' DO NOTHING`,
		id, actorID, empNo, actorName, actorRoles,
		action, strings.TrimSpace(entry.TargetType), strings.TrimSpace(entry.TargetID),
		string(summaryBytes), status,
		strings.TrimSpace(entry.Source), strings.TrimSpace(entry.IPOrChannel), dedupPtr,
	)
	if err != nil {
		log.Printf("warn: record admin audit action=%s target=%s/%s failed: %v",
			action, entry.TargetType, entry.TargetID, err)
	}
	return err
}

func (s *Server) recordAuditFromContext(c *gin.Context, actorUserID, action, targetType, targetID, status, source string, summary any) {
	if s == nil {
		return
	}
	ctx := context.Background()
	ip := ""
	if c != nil {
		if c.Request != nil {
			ctx = c.Request.Context()
		}
		ip = strings.TrimSpace(c.ClientIP())
	}
	if strings.TrimSpace(source) == "" {
		source = "api"
	}
	_ = s.RecordAdminAudit(ctx, AdminAuditEntry{
		ActorUserID: strings.TrimSpace(actorUserID),
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		Summary:     summary,
		Status:      status,
		Source:      source,
		IPOrChannel: ip,
	})
}
