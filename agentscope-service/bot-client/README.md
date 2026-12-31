# Bot 广场前端（Java 适配）

这是从 Python 示例 `bot_client` 拷过来的界面。界面本身不改交互，由本目录的 `adapter` 把原来的 `/bot-plaza`、`/chat`、`/sessions`、`/schedule`、`/credential` 转到 AgentScope Java Service。

## 本地启动

先保证 Java 网关在 `http://localhost:28080` 可用。前端直接调用 Java 接口，不再启动适配层。

```bash
cd agentscope-service/bot-client
npm install
npm run dev
```

浏览器打开 `http://localhost:52774`，使用 Java 账号登录。本地默认是 `admin` / `admin`。登录按钮下方的 BGI 图标走公司统一登录（UMS / IAM）。

Java 网关默认 `http://localhost:28080`。可用环境变量覆盖：

- `JAVA_BASE`
- `JAVA_CONTROL_BASE`
- `JAVA_DATA_BASE`
- `JAVA_TENANT`
- `JAVA_NAMESPACE`
- `BOT_ADAPTER_PORT`
- `BUILDER_INTERNAL_TOKEN`
- `JAVA_ADMIN_USERNAME` / `JAVA_ADMIN_PASSWORD`（注册新账号、统一登录自动建号时用来调用管理接口）
- `BOT_PUBLIC_BASE`（默认 `http://localhost:52774`）
- `OAUTH2_UMS_CLIENT_ID` / `OAUTH2_UMS_CLIENT_SECRET`
- `OAUTH2_UMS_AUTHORIZATION_URI` / `OAUTH2_UMS_TOKEN_URI` / `OAUTH2_UMS_USER_INFO_URI`
- `OAUTH2_UMS_REDIRECT_URI`（默认 `{BOT_PUBLIC_BASE}/bot-plaza/auth/sso/callback`）
