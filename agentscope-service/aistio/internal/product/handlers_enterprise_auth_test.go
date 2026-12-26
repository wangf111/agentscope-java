// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEnterpriseAuthInternalTokenRequired(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	w := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/enterprise/users", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d: %s", w.Code, w.Body.String())
	}
}

func TestEnterpriseProfileUpsertAndRequery(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	uid := "ent-u-" + plazaNewID()[:8]
	empNo := "BGI" + plazaNewID()[:6]

	// First upsert with optional fields empty (must not fail)
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/enterprise/profiles/upsert", map[string]any{
		"user_id":         uid,
		"provider":        "bgi_iam",
		"external_sub":    empNo,
		"employee_no":     empNo,
		"display_name":    "张测试",
		"bootstrap_admin": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("upsert profile failed: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Profile         enterpriseProfileDTO `json:"profile"`
		EnterpriseRoles []string             `json:"enterprise_roles"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Profile.EmployeeNo != empNo || res.Profile.DisplayName != "张测试" {
		t.Fatalf("unexpected profile: %+v", res.Profile)
	}
	if len(res.EnterpriseRoles) != 1 || res.EnterpriseRoles[0] != "member" {
		t.Fatalf("expected [member], got %v", res.EnterpriseRoles)
	}

	// Second upsert fills email/department/dingtalk and preserves existing fields
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/enterprise/profiles/upsert", map[string]any{
		"user_id":           uid,
		"email":             "zhang@genomics.cn",
		"department":        "华大研究院",
		"dingtalk_union_id": "dt-union-001",
		"dingtalk_staff_id": "dt-staff-001",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("second upsert failed: %d %s", w.Code, w.Body.String())
	}

	// Re-query simulates adapter restart
	gw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/enterprise/users/"+uid, nil)
	if gw.Code != http.StatusOK {
		t.Fatalf("get user failed: %d %s", gw.Code, gw.Body.String())
	}
	var got enterpriseUserDTO
	if err := json.Unmarshal(gw.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.EmployeeNo != empNo || got.DisplayName != "张测试" || got.Email != "zhang@genomics.cn" || got.Department != "华大研究院" || got.DingtalkUnionID != "dt-union-001" {
		t.Fatalf("re-queried profile mismatch: %+v", got)
	}
}

func TestEnterpriseSsoCredentialEncryptedAtRest(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	uid := "ent-sso-" + plazaNewID()[:8]
	secret := "Sso-VerySecret-998877-" + plazaNewID()[:6]

	w := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/sso-credentials/"+uid, map[string]any{
		"secret": secret,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put sso credential failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secret) {
		t.Fatalf("PUT response must not echo plaintext secret")
	}

	// Verify DB column does NOT contain plaintext
	var rawCipher string
	err := s.db.Pool.QueryRow(context.Background(),
		`SELECT secret_ciphertext FROM cp.enterprise_sso_credentials WHERE user_id = $1`, uid,
	).Scan(&rawCipher)
	if err != nil {
		t.Fatalf("query ciphertext failed: %v", err)
	}
	if rawCipher == "" || strings.Contains(rawCipher, secret) || strings.Contains(rawCipher, "VerySecret") {
		t.Fatalf("ciphertext must be encrypted and not contain plaintext, got: %q", rawCipher)
	}

	// Decrypt read via internal API
	gw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/enterprise/sso-credentials/"+uid, nil)
	if gw.Code != http.StatusOK {
		t.Fatalf("get sso credential failed: %d %s", gw.Code, gw.Body.String())
	}
	var cred struct {
		UserID string `json:"user_id"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(gw.Body.Bytes(), &cred); err != nil {
		t.Fatal(err)
	}
	if cred.Secret != secret {
		t.Fatalf("decrypted secret mismatch: got %q want %q", cred.Secret, secret)
	}
}

func TestEnterpriseRolesLastAdminGuardAndPlatformAdminCompat(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	// Clean any preexisting admins in test DB for deterministic last-admin test
	// (isolated temporary PG instance in test runs).
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.enterprise_user_roles`)
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.users SET roles_csv = 'user' WHERE (',' || roles_csv || ',') LIKE '%,admin,%'`)

	u1 := "ent-adm1-" + plazaNewID()[:8]
	u2 := "ent-adm2-" + plazaNewID()[:8]
	uPlat := "ent-plat-" + plazaNewID()[:8]

	// Bootstrap u1 as sole admin
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/enterprise/profiles/upsert", map[string]any{
		"user_id":         u1,
		"employee_no":     "E0001",
		"display_name":    "超管一号",
		"bootstrap_admin": true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap u1 failed: %d %s", w.Code, w.Body.String())
	}

	// Reject invalid role
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/users/"+u1+"/roles", map[string]any{
		"roles": []string{"member", "super_hacker"},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid role, got %d: %s", w.Code, w.Body.String())
	}

	// Attempt to revoke admin from sole admin u1 -> MUST return 409 Conflict
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/users/"+u1+"/roles", map[string]any{
		"roles":      []string{"member", "bot_admin"},
		"granted_by": u1,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 when revoking last admin, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "不能撤销系统中最后一名超级管理员角色") {
		t.Fatalf("expected Chinese last-admin message, got: %s", w.Body.String())
	}

	// Grant u2 bot_admin + reviewer + admin
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/users/"+u2+"/roles", map[string]any{
		"roles":      []string{"bot_admin", "reviewer", "admin"},
		"granted_by": u1,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("grant u2 admin failed: %d %s", w.Code, w.Body.String())
	}

	// Now revoking admin from u1 succeeds because u2 is still an admin
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/users/"+u1+"/roles", map[string]any{
		"roles":      []string{"member", "reviewer"},
		"granted_by": u2,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("revoking u1 admin when u2 exists should succeed, got %d: %s", w.Code, w.Body.String())
	}

	// Platform admin compatibility: cp.users with roles_csv='admin' automatically gets effective admin role
	_, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1, $2, 'hash', 'user,admin', $3)`,
		uPlat, "plat_"+plazaNewID()[:6], time.Now().UnixMilli(),
	)
	if err != nil {
		t.Fatalf("insert platform admin failed: %v", err)
	}
	gw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/enterprise/users/"+uPlat, nil)
	if gw.Code != http.StatusOK {
		t.Fatalf("get platform admin failed: %d %s", gw.Code, gw.Body.String())
	}
	var platDTO enterpriseUserDTO
	if err := json.Unmarshal(gw.Body.Bytes(), &platDTO); err != nil {
		t.Fatal(err)
	}
	if !platDTO.IsPlatformAdmin {
		t.Fatalf("expected is_platform_admin=true")
	}
	hasAdmin := false
	for _, role := range platDTO.EnterpriseRoles {
		if role == "admin" {
			hasAdmin = true
		}
	}
	if !hasAdmin {
		t.Fatalf("expected platform admin to include enterprise role admin, got %v", platDTO.EnterpriseRoles)
	}

	// List users should include u1, u2, uPlat
	lw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/enterprise/users", nil)
	if lw.Code != http.StatusOK {
		t.Fatalf("list users failed: %d %s", lw.Code, lw.Body.String())
	}
	if !strings.Contains(lw.Body.String(), u1) || !strings.Contains(lw.Body.String(), uPlat) {
		t.Fatalf("list users missing expected entries: %s", lw.Body.String())
	}
}
