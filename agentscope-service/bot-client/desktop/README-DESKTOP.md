# 华大智能体工作台 — 桌面客户端（Electron 轻量外壳）

独立封装于 `agentscope-service/bot-client/desktop/`，零侵入承载 `bot-client` 前端静态产物与本地轻适配层（`adapter/server.mjs`），不影响原有 Web 模式开发、测试与部署。

## 核心能力
- **开箱即用**：默认本地托管模式（`embedded`）在 `127.0.0.1` 随机空闲端口自动拉起内置静态页与适配层；也可在桌面设置页切换为「远程直连企业内网地址」。
- **托盘常驻与窗口保持**：系统托盘支持一键显示/隐藏、打开 Bot 广场、导入 `.agentscope-bot.json`、打开桌面设置与更新；窗口位置与尺寸持久化并自动纠正离屏坐标。
- **内网安全自动更新**：默认更新源留空（绝不硬编码外网依赖），支持企业内网标准 `latest.json` 与 GitHub Releases API 兼容格式；内置 SemVer 防降级、HTTPS/内网私网协议白名单、下载流式 SHA256 强制校验（不匹配立即删临时文件并阻断安装）。

## 一键构建命令

先构建 `bot-client` 前端静态产物（位于 `../dist`）：

```bash
cd agentscope-service/bot-client
npm ci
npm run build
```

然后安装桌面端依赖并按目标平台出包：

```bash
cd agentscope-service/bot-client/desktop
npm install

# 运行桌面外壳自动化单测
npm test

# Linux（当前盒子可直接出包：linux-unpacked + AppImage）
npm run dist:linux
# 或仅出免封装目录包：
npm run pack:linux

# Windows（在 Windows 本机或 Windows CI 执行，产出 NSIS 安装器 .exe 与 Portable 免安装版）
npm run dist:win

# macOS（在 macOS 本机或 macOS CI 执行，产出 .dmg 与 .zip）
npm run dist:mac
```

打包产物统一输出在 `desktop/release/`（已被 `desktop/.gitignore` 忽略，切勿提交进 git）。

## 企业内网 `latest.json` 清单规范

将构建产物与 `latest.json` 托管在企业内网静态文件服务（HTTPS 或内网私网 HTTP），并在桌面端「桌面设置与更新」填入该地址：

```json
{
  "version": "0.2.0",
  "pubDate": "2026-12-26T10:00:00Z",
  "notes": "1. 新增桌面端托盘快捷导入 Bot 包\n2. 优化内网自动更新 SHA256 校验提示",
  "platforms": {
    "win32-x64": {
      "url": "https://intranet.genomics.local/releases/huada-harness-desktop-0.2.0-x64.exe",
      "sha256": "<64位小写十六进制SHA256>",
      "size": 85000000
    },
    "linux-x64": {
      "url": "https://intranet.genomics.local/releases/huada-harness-desktop-0.2.0-x64.AppImage",
      "sha256": "<64位小写十六进制SHA256>",
      "size": 92000000
    },
    "darwin-arm64": {
      "url": "https://intranet.genomics.local/releases/huada-harness-desktop-0.2.0-arm64.dmg",
      "sha256": "<64位小写十六进制SHA256>",
      "size": 88000000
    }
  }
}
```

### 生成 SHA256 校验值

- Linux: `sha256sum release/huada-harness-desktop-0.2.0-x64.AppImage`
- macOS: `shasum -a 256 release/huada-harness-desktop-0.2.0-arm64.dmg`
- Windows PowerShell: `Get-FileHash release\huada-harness-desktop-0.2.0-x64.exe -Algorithm SHA256`

## Windows 原生发版模板

Windows NSIS 发版工作流模板位于 `agentscope-service/bot-client/desktop/docs/desktop-windows-release.yml`。启用 GitHub Actions 自动发版时，可将该模板复制至仓库 `.github/workflows/desktop-windows-release.yml`。
