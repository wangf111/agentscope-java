#!/usr/bin/env bash
set -euo pipefail

# Single fixed regression command for "Rules over History" (v3)
# Usage: bash agentscope-service/scripts/verify-rules-over-history.sh [base_ref]
BASE_REF="${1:-origin/stable/v2.0.5}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
MVN="${MVN_BIN:-/home/box/.local/opt/apache-maven-3.9.9/bin/mvn}"
M2_REPO="${M2_REPO:-/home/box/.local/m2-stability/repository}"
GO_BIN="${GO_BIN:-/usr/local/bin/go}"
export JAVA_HOME="${JAVA_HOME:-/home/box/.local/opt/jdk-21.0.13.1+2}"

echo "=== 1. Upstream zero-change guard ==="
UPSTREAM_DIFF="$(git -C "$REPO_ROOT" diff --stat "$BASE_REF"..HEAD -- agentscope-core agentscope-harness agentscope-extensions Dockerfile)"
if [ -n "$UPSTREAM_DIFF" ]; then
  echo "ERROR: Upstream files modified!"
  echo "$UPSTREAM_DIFF"
  exit 1
fi
echo "OK: upstream diff is empty."

echo "=== 2. Dataplane Java unit tests (observability, tail reminder, tool exclusion, compaction) ==="
"$MVN" -f "$REPO_ROOT/pom.xml" -Dmaven.repo.local="$M2_REPO" -pl agentscope-service/service-dataplane \
  -Dtest=ModelRequestStructureOtelMiddlewareTest,BotRulesTailReminderMiddlewareTest,ForkSandboxScriptFirstMiddlewareTest,ForkSandboxToolsGuidanceMiddlewareTest,TextOnlyCompactionModelTest,ContextCompactionPropertiesTest,SessionCompactionServiceTest,BotDelegationGuidanceMiddlewareTest,BotDelegationToolsTest,MultiKeywordMemorySearchToolTest \
  test

echo "=== 3. Aistio Go unit tests (if AISTIO_TEST_POSTGRES_DSN is set) ==="
if [ -n "${AISTIO_TEST_POSTGRES_DSN:-}" ]; then
  (cd "$REPO_ROOT/agentscope-service/aistio" && "$GO_BIN" test -p 1 -race -count=1 ./internal/store/postgres ./internal/store ./internal/collaboration ./internal/orchestration)
else
  echo "SKIP: set AISTIO_TEST_POSTGRES_DSN to run Postgres-backed Go tests."
fi

echo "=== ALL REGRESSION CHECKS PASSED ==="
