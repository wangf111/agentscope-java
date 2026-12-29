package product

import (
	"context"
	"encoding/json"
	"testing"
)

// ensureTestVaultMasterKey injects a test-only vault master key when a test
// constructs Server without BUILDER_VAULT_MASTER_KEY. Production encryption
// still refuses writes when the master key is absent.
func ensureTestVaultMasterKey(s *Server) {
	if s == nil {
		return
	}
	if s.vaultKeyRing != nil || len(s.vaultKey) > 0 || s.cfg.VaultMasterKey != "" {
		return
	}
	s.vaultKeyRing = newVaultKeyRing("test-product-vault-master-key", s.cfg.JWTSecret)
}

// grantTestNamespaceDiscovery adds test users to the default namespace membership
// when a shared isolated database already has an access policy. It restores the
// original payload afterwards. Production authorization is unchanged.
func grantTestNamespaceDiscovery(t *testing.T, s *Server, users ...string) {
	t.Helper()
	if s == nil || s.db == nil || !s.pgTableExists(context.Background(), "rt.access_namespaces") {
		return
	}
	ctx := context.Background()
	var payload []byte
	err := s.db.Pool.QueryRow(ctx, `SELECT payload FROM rt.access_namespaces WHERE tenant='default' AND name='default'`).Scan(&payload)
	if err != nil || len(payload) == 0 {
		return
	}
	var doc map[string]any
	if json.Unmarshal(payload, &doc) != nil {
		return
	}
	original := append([]byte(nil), payload...)
	members, _ := doc["members"].(map[string]any)
	if members == nil {
		members = map[string]any{}
	}
	for _, u := range users {
		if u == "" {
			continue
		}
		if _, ok := members[u]; !ok {
			members[u] = []string{"member"}
		}
	}
	doc["members"] = members
	next, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Pool.Exec(ctx, `UPDATE rt.access_namespaces SET payload=$1 WHERE tenant='default' AND name='default'`, next); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(context.Background(), `UPDATE rt.access_namespaces SET payload=$1 WHERE tenant='default' AND name='default'`, original)
	})
}
