import test from "node:test";
import assert from "node:assert/strict";
import {
  BOT_PACKAGE_SCHEMA,
  buildSanitizedBotPackage,
  validateBotPackage,
  extractMissingCredentialRequirements,
  safePackageFilename,
} from "./bot-package.mjs";

test("buildSanitizedBotPackage strips MCP headers, env, query secrets, connector creds, and private data", () => {
  const pkg = buildSanitizedBotPackage({
    agent: {
      catalog: {
        displayName: "生信代码助手",
        description: "帮助分析生信流程脚本",
      },
      definition: {
        name: "生信代码助手",
        system: "你是生信代码专家。",
        skills: ["nextflow", { name: "python-bio" }],
        mcpServers: [
          {
            name: "internal-wiki",
            url: "https://mcp.example.internal/wiki?token=super-secret-q&mode=read",
            transport: "streamable_http",
            headers: {
              Authorization: "Bearer sk-real-token-123",
              "X-Api-Key": "ak-real-456",
            },
            env: {
              DB_PASSWORD: "pw-real-789",
            },
          },
        ],
        memory: ["user secret preference"],
        chat_history: [{ role: "user", content: "private chat" }],
        sessions: [{ id: "sess-1" }],
      },
    },
    connectorBindings: [
      {
        template_id: "dingtalk-oa",
        name: "钉钉通知",
        credentials: {
          appKey: "ding-real-key",
          appSecret: "ding-real-secret",
        },
      },
    ],
    connectorTemplates: [
      {
        id: "dingtalk-oa",
        name: "钉钉办公连接器",
        credentialSchema: [
          { key: "appKey", label: "App Key" },
          { key: "appSecret", label: "App Secret" },
        ],
      },
    ],
    authorDisplay: "张工",
    category: "研发效率",
    version: "1.1.0",
  });

  assert.equal(pkg.schema_version, BOT_PACKAGE_SCHEMA);
  assert.equal(pkg.metadata.name, "生信代码助手");
  assert.equal(pkg.metadata.author_display, "张工");
  assert.deepEqual(pkg.config.skills, ["nextflow", "python-bio"]);
  assert.equal(pkg.config.mcp_servers.length, 1);
  assert.equal(pkg.config.mcp_servers[0].url, "https://mcp.example.internal/wiki?mode=read");
  assert.deepEqual(pkg.config.mcp_servers[0].stripped_secret_keys, [
    "Authorization",
    "X-Api-Key",
    "env:DB_PASSWORD",
    "query:token",
  ]);
  assert.deepEqual(pkg.config.connectors, [
    {
      template_id: "dingtalk-oa",
      name: "钉钉办公连接器",
      required_credential_fields: ["appKey", "appSecret"],
    },
  ]);

  // Ensure ZERO secret values or private data exist in serialized JSON
  const serialized = JSON.stringify(pkg);
  for (const leaked of [
    "sk-real-token-123",
    "ak-real-456",
    "pw-real-789",
    "super-secret-q",
    "ding-real-key",
    "ding-real-secret",
    "user secret preference",
    "private chat",
    "sess-1",
  ]) {
    assert.equal(serialized.includes(leaked), false, `expected no leak of ${leaked}`);
  }
  assert.equal(pkg.sanitization.stripped_secrets_count, 6);
  assert.ok(pkg.sanitization.excluded_private_data.includes("memory"));
  assert.ok(pkg.sanitization.excluded_private_data.includes("chat_history"));

  // Round-trip validate must succeed
  const validated = validateBotPackage(serialized);
  assert.equal(validated.metadata.name, "生信代码助手");
});

test("validateBotPackage rejects wrong schema, plaintext secrets, and private data", () => {
  assert.throws(() => validateBotPackage({ schema_version: "unknown/v0", metadata: { name: "x" }, config: {} }), /不支持的包版本/);

  assert.throws(
    () =>
      validateBotPackage({
        schema_version: BOT_PACKAGE_SCHEMA,
        metadata: { name: "bad-bot" },
        config: { system_prompt: "hi", api_key: "sk-plaintext" },
      }),
    /疑似明文密钥/,
  );

  assert.throws(
    () =>
      validateBotPackage({
        schema_version: BOT_PACKAGE_SCHEMA,
        metadata: { name: "bad-header-bot" },
        config: {
          mcp_servers: [{ name: "s1", url: "https://example.com", headers: { Authorization: "Bearer x" } }],
        },
      }),
    /未剥离的敏感容器/,
  );

  assert.throws(
    () =>
      validateBotPackage({
        schema_version: BOT_PACKAGE_SCHEMA,
        metadata: { name: "bad-mem-bot" },
        config: { system_prompt: "hi" },
        chat_history: ["secret"],
      }),
    /禁止导出的私有数据/,
  );
});

test("extractMissingCredentialRequirements lists connectors and stripped MCP keys", () => {
  const pkg = {
    schema_version: BOT_PACKAGE_SCHEMA,
    metadata: { name: "测试Bot" },
    config: {
      system_prompt: "hi",
      skills: [],
      mcp_servers: [
        { name: "jira-mcp", url: "https://mcp.internal/jira", transport: "streamable_http", stripped_secret_keys: ["Authorization"] },
        { name: "public-mcp", url: "https://mcp.internal/pub", transport: "sse", stripped_secret_keys: [] },
      ],
      connectors: [
        { template_id: "dingtalk", name: "钉钉", required_credential_fields: ["appKey", "appSecret"] },
        { template_id: "rss", name: "公开RSS", required_credential_fields: [] },
      ],
    },
  };
  const missing = extractMissingCredentialRequirements(pkg);
  assert.equal(missing.length, 2);
  assert.deepEqual(missing[0], {
    kind: "connector",
    template_id: "dingtalk",
    name: "钉钉",
    required_fields: ["appKey", "appSecret"],
  });
  assert.deepEqual(missing[1], {
    kind: "mcp",
    name: "jira-mcp",
    url: "https://mcp.internal/jira",
    required_fields: ["Authorization"],
  });
});

test("safePackageFilename produces .agentscope-bot.json", () => {
  assert.equal(safePackageFilename("生信助手 v1"), "生信助手-v1.agentscope-bot.json");
  assert.equal(safePackageFilename("  "), "bot.agentscope-bot.json");
});
