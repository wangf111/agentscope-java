import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { fileURLToPath } from "node:url";
import { app, BrowserWindow, dialog, ipcMain, Menu, nativeImage, screen, shell, Tray } from "electron";
import {
  APP_DISPLAY_NAME,
  createConfigStore,
  isAllowedHttpOrHttpsUrl,
  MIN_WINDOW_HEIGHT,
  MIN_WINDOW_WIDTH,
} from "./config-store.mjs";
import { startEmbeddedServer } from "./embedded-server.mjs";
import {
  checkForUpdates,
  createElectronAutoUpdaterBridge,
  currentPlatformKey,
  deriveUpdateFeedUrl,
  downloadAndVerifyUpdate,
} from "./updater.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const pkgJson = JSON.parse(fs.readFileSync(path.join(__dirname, "package.json"), "utf8"));
const APP_VERSION = pkgJson.version || "0.1.0";

const allowMulti = process.env.HARNESS_DESKTOP_ALLOW_MULTI === "1";
if (!allowMulti) {
  const gotLock = app.requestSingleInstanceLock();
  if (!gotLock) {
    app.quit();
  }
}

let mainWindow = null;
let tray = null;
let embeddedServer = null;
let isQuitting = false;
let currentActiveUrl = "";
let needsServerSetup = false;
let lastLoadError = "";
let startupUpdateChecked = false;
let autoUpdaterBridge = null;
let pendingPackageFile = findBotPackageArg(process.argv);
const verifiedUpdatePaths = new Set();

function findBotPackageArg(argv) {
  if (!Array.isArray(argv)) return "";
  for (const arg of argv) {
    if (typeof arg === "string" && arg.toLowerCase().endsWith(".agentscope-bot.json") && fs.existsSync(arg)) {
      return path.resolve(arg);
    }
  }
  return "";
}

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) {
    c ^= buf[i];
    for (let k = 0; k < 8; k++) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
  }
  return (c ^ 0xffffffff) >>> 0;
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length, 0);
  const typeBuf = Buffer.from(type, "ascii");
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
  return Buffer.concat([len, typeBuf, data, crcBuf]);
}

function createFallbackIcon() {
  const size = 24;
  const raw = Buffer.alloc((size * 4 + 1) * size);
  const cx = (size - 1) / 2;
  const cy = (size - 1) / 2;
  for (let y = 0; y < size; y++) {
    const rowStart = y * (size * 4 + 1);
    raw[rowStart] = 0;
    for (let x = 0; x < size; x++) {
      const idx = rowStart + 1 + x * 4;
      const dist = Math.hypot(x - cx, y - cy);
      if (dist <= 9.5) {
        const isInner =
          (x >= 7 && x <= 9 && y >= 7 && y <= 16) ||
          (x >= 14 && x <= 16 && y >= 7 && y <= 16) ||
          (x >= 9 && x <= 14 && y >= 11 && y <= 12);
        if (isInner) {
          raw[idx] = 255;
          raw[idx + 1] = 255;
          raw[idx + 2] = 255;
          raw[idx + 3] = 255;
        } else {
          raw[idx] = 0;
          raw[idx + 1] = 113;
          raw[idx + 2] = 227;
          raw[idx + 3] = 255;
        }
      } else {
        raw[idx] = 0;
        raw[idx + 1] = 0;
        raw[idx + 2] = 0;
        raw[idx + 3] = 0;
      }
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(size, 0);
  ihdr.writeUInt32BE(size, 4);
  ihdr[8] = 8;
  ihdr[9] = 6;
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;
  const png = Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", zlib.deflateSync(raw)),
    pngChunk("IEND", Buffer.alloc(0)),
  ]);
  return nativeImage.createFromBuffer(png);
}

function resolveAppIcon() {
  const candidates = [
    path.join(__dirname, "build", "icon.png"),
    ...(app.isPackaged ? [path.join(process.resourcesPath, "build", "icon.png")] : []),
  ];
  for (const iconPath of candidates) {
    if (fs.existsSync(iconPath)) {
      const img = nativeImage.createFromPath(iconPath);
      if (img && !img.isEmpty()) return img;
    }
  }
  return createFallbackIcon();
}

function resolveResourcePaths() {
  if (app.isPackaged) {
    return {
      distDir: path.join(process.resourcesPath, "bot-client-dist"),
      adapterEntry: path.join(process.resourcesPath, "bot-client-adapter", "server.mjs"),
      enterpriseDefaultsPath: path.join(process.resourcesPath, "enterprise-defaults.json"),
    };
  }
  const botClientRoot = path.resolve(__dirname, "..");
  return {
    distDir: path.join(botClientRoot, "dist"),
    adapterEntry: path.join(botClientRoot, "adapter", "server.mjs"),
    enterpriseDefaultsPath: path.join(__dirname, "enterprise-defaults.json"),
  };
}

function getConfigStore() {
  const customPath = process.env.HARNESS_DESKTOP_CONFIG_PATH;
  const configPath = customPath || path.join(app.getPath("userData"), "desktop-config.json");
  const { enterpriseDefaultsPath } = resolveResourcePaths();
  const customDefaults = process.env.HARNESS_DESKTOP_DEFAULTS_PATH || enterpriseDefaultsPath;
  return createConfigStore(configPath, { enterpriseDefaultsPath: customDefaults });
}

function getDisplays() {
  try {
    return screen.getAllDisplays();
  } catch {
    return [];
  }
}

function emitNavigate(payload) {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  mainWindow.show();
  mainWindow.focus();
  mainWindow.webContents.send("desktop:navigate", payload);
}

function emitUpdateStatus(payload) {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  mainWindow.webContents.send("desktop:update-status", payload);
}

async function readBotPackageFile(filePath) {
  const rawText = fs.readFileSync(filePath, "utf8");
  JSON.parse(rawText);
  return { fileName: path.basename(filePath), rawText };
}

async function pickAndReadBotPackage() {
  const result = await dialog.showOpenDialog(mainWindow || undefined, {
    title: "选择 Bot 导出包（.agentscope-bot.json）",
    properties: ["openFile"],
    filters: [
      { name: "AgentScope Bot 包", extensions: ["json"] },
      { name: "所有文件", extensions: ["*"] },
    ],
  });
  if (result.canceled || !result.filePaths?.length) {
    return { canceled: true };
  }
  const data = await readBotPackageFile(result.filePaths[0]);
  return { canceled: false, ...data };
}

async function startStaticSetupServer() {
  const { distDir, adapterEntry } = resolveResourcePaths();
  if (embeddedServer) {
    await embeddedServer.close();
    embeddedServer = null;
  }
  embeddedServer = await startEmbeddedServer({
    distDir,
    adapterEntry,
    startAdapter: false,
  });
  currentActiveUrl = embeddedServer.baseUrl;
  return currentActiveUrl;
}

async function ensureActiveUrl(config) {
  if (config.mode === "remote") {
    if (isAllowedHttpOrHttpsUrl(config.remoteUrl, { allowInsecureIntranet: true })) {
      if (embeddedServer) {
        await embeddedServer.close();
        embeddedServer = null;
      }
      needsServerSetup = false;
      lastLoadError = "";
      currentActiveUrl = config.remoteUrl;
      return currentActiveUrl;
    }
    needsServerSetup = true;
    lastLoadError = "";
    return startStaticSetupServer();
  }

  needsServerSetup = false;
  lastLoadError = "";
  const { distDir, adapterEntry } = resolveResourcePaths();
  const dataDir = path.join(app.getPath("userData"), "adapter-data");
  const startAdapter = process.env.HARNESS_DESKTOP_NO_ADAPTER !== "1";
  const proxyPort = Number(process.env.HARNESS_DESKTOP_PROXY_PORT || 0);

  if (embeddedServer) {
    await embeddedServer.close();
    embeddedServer = null;
  }

  embeddedServer = await startEmbeddedServer({
    distDir,
    adapterEntry,
    dataDir,
    backendServiceUrl: config.backendServiceUrl || "",
    startAdapter,
    proxyPort,
  });
  currentActiveUrl = embeddedServer.baseUrl;
  return currentActiveUrl;
}

async function initAutoUpdater(configStore) {
  if (!app.isPackaged || autoUpdaterBridge) return autoUpdaterBridge;
  try {
    const mod = await import("electron-updater");
    const updater = mod.autoUpdater || mod.default?.autoUpdater;
    if (updater) {
      autoUpdaterBridge = createElectronAutoUpdaterBridge({
        autoUpdater: updater,
        currentVersion: APP_VERSION,
        getConfig: () => configStore.load(getDisplays()),
        getActiveUrl: () => currentActiveUrl,
        onStatus: (status) => emitUpdateStatus(status),
      });
    }
  } catch (err) {
    console.warn("[desktop] electron-updater init skipped:", err?.message || err);
  }
  return autoUpdaterBridge;
}

async function runStartupSilentUpdateCheck(configStore) {
  if (startupUpdateChecked) return;
  startupUpdateChecked = true;
  const config = configStore.load(getDisplays());
  const feedUrl = deriveUpdateFeedUrl(config, currentActiveUrl);
  if (!feedUrl) return;
  if (!isAllowedHttpOrHttpsUrl(feedUrl, { allowInsecureIntranet: config.allowInsecureIntranetUpdate })) {
    return;
  }
  try {
    if (app.isPackaged) {
      const bridge = await initAutoUpdater(configStore);
      if (bridge) {
        await bridge.checkForUpdates({ silent: true });
        return;
      }
    }
    const result = await checkForUpdates({
      currentVersion: APP_VERSION,
      feedUrl,
      platformKey: currentPlatformKey(),
      allowInsecureIntranet: config.allowInsecureIntranetUpdate,
      silentOnNetworkError: true,
    });
    if (result.status === "available") {
      emitUpdateStatus(result);
    }
  } catch (err) {
    console.warn("[desktop] silent update check skipped:", err?.message || err);
  }
}

function createTray(configStore) {
  if (tray) return;
  try {
    const icon = resolveAppIcon();
    tray = new Tray(icon.resize({ width: 20, height: 20 }));
    tray.setToolTip(`${APP_DISPLAY_NAME} v${APP_VERSION}`);
    const menu = Menu.buildFromTemplate([
      {
        label: "打开主窗口",
        click: () => {
          if (mainWindow) {
            mainWindow.show();
            mainWindow.focus();
          }
        },
      },
      {
        label: "打开 Bot 广场",
        click: () => emitNavigate({ action: "open-plaza" }),
      },
      {
        label: "导入 Bot 包 (.agentscope-bot.json)",
        click: async () => {
          try {
            const picked = await pickAndReadBotPackage();
            if (!picked.canceled) {
              emitNavigate({
                action: "import-bot-package",
                fileName: picked.fileName,
                rawText: picked.rawText,
              });
            }
          } catch (err) {
            console.error("[desktop-tray] import package failed:", err?.message || err);
          }
        },
      },
      {
        label: "桌面设置与更新",
        click: () => emitNavigate({ action: "open-desktop-settings" }),
      },
      { type: "separator" },
      {
        label: `退出 ${APP_DISPLAY_NAME}`,
        click: () => {
          isQuitting = true;
          app.quit();
        },
      },
    ]);
    tray.setContextMenu(menu);
    tray.on("click", () => {
      if (!mainWindow) return;
      if (mainWindow.isVisible()) {
        mainWindow.hide();
      } else {
        mainWindow.show();
        mainWindow.focus();
      }
    });
  } catch (err) {
    console.warn("[desktop] tray unavailable in current environment:", err?.message || err);
  }
}

async function createMainWindow(configStore) {
  const config = configStore.load(getDisplays());
  const bounds = config.windowBounds;
  const targetUrl = await ensureActiveUrl(config);

  mainWindow = new BrowserWindow({
    title: APP_DISPLAY_NAME,
    icon: resolveAppIcon(),
    width: bounds.width,
    height: bounds.height,
    ...(bounds.x !== null && bounds.y !== null ? { x: bounds.x, y: bounds.y } : {}),
    minWidth: MIN_WINDOW_WIDTH,
    minHeight: MIN_WINDOW_HEIGHT,
    backgroundColor: "#f5f5f7",
    show: false,
    webPreferences: {
      preload: path.join(__dirname, "preload.mjs"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: false,
    },
  });

  if (bounds.maximized) {
    mainWindow.maximize();
  }

  let saveTimer = null;
  const persistBounds = () => {
    if (!mainWindow || mainWindow.isDestroyed()) return;
    const isMax = mainWindow.isMaximized();
    const b = isMax ? mainWindow.getNormalBounds() : mainWindow.getBounds();
    configStore.save(
      {
        windowBounds: {
          width: b.width,
          height: b.height,
          x: b.x,
          y: b.y,
          maximized: isMax,
        },
      },
      getDisplays(),
    );
  };
  const schedulePersistBounds = () => {
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(persistBounds, 300);
  };

  mainWindow.on("resize", schedulePersistBounds);
  mainWindow.on("move", schedulePersistBounds);
  mainWindow.on("maximize", schedulePersistBounds);
  mainWindow.on("unmaximize", schedulePersistBounds);

  mainWindow.on("close", (event) => {
    persistBounds();
    const latest = configStore.load(getDisplays());
    if (!isQuitting && latest.minimizeToTray && tray) {
      event.preventDefault();
      mainWindow.hide();
    }
  });

  mainWindow.once("ready-to-show", () => {
    mainWindow?.show();
  });

  mainWindow.webContents.on("did-fail-load", async (_event, errorCode, errorDescription, validatedURL, isMainFrame) => {
    if (!isMainFrame || errorCode === -3) return;
    const latest = configStore.load(getDisplays());
    if (latest.mode === "remote" && !needsServerSetup) {
      lastLoadError = `无法连接企业服务端（${validatedURL || latest.remoteUrl}）：${errorDescription || errorCode}`;
      needsServerSetup = true;
      try {
        const fallbackUrl = await startStaticSetupServer();
        if (mainWindow && !mainWindow.isDestroyed()) {
          await mainWindow.loadURL(fallbackUrl);
        }
      } catch (err) {
        console.error("[desktop] failed to load setup fallback:", err?.message || err);
      }
    }
  });

  mainWindow.webContents.on("did-finish-load", async () => {
    if (pendingPackageFile && fs.existsSync(pendingPackageFile)) {
      const target = pendingPackageFile;
      pendingPackageFile = "";
      try {
        const data = await readBotPackageFile(target);
        emitNavigate({ action: "import-bot-package", ...data });
      } catch (err) {
        console.warn("[desktop] failed to open initial bot package:", err?.message || err);
      }
    }
    if (!startupUpdateChecked) {
      setTimeout(() => {
        runStartupSilentUpdateCheck(configStore).catch(() => {});
      }, 3000);
    }
  });

  await mainWindow.loadURL(targetUrl);
}

function registerIpc(configStore) {
  ipcMain.handle("desktop:get-info", () => {
    const config = configStore.load(getDisplays());
    return {
      appName: APP_DISPLAY_NAME,
      version: APP_VERSION,
      platform: process.platform,
      arch: process.arch,
      platformKey: currentPlatformKey(),
      mode: config.mode,
      activeUrl: currentActiveUrl,
      adapterReady: Boolean(embeddedServer?.adapterReady),
      isPackaged: app.isPackaged,
      needsServerSetup,
      lastLoadError,
    };
  });

  ipcMain.handle("desktop:get-config", () => {
    return configStore.load(getDisplays());
  });

  ipcMain.handle("desktop:save-config", async (_event, patch) => {
    const prev = configStore.load(getDisplays());
    const next = configStore.save(patch, getDisplays());
    const urlChanged =
      prev.mode !== next.mode ||
      prev.remoteUrl !== next.remoteUrl ||
      prev.backendServiceUrl !== next.backendServiceUrl ||
      needsServerSetup;

    if (urlChanged) {
      const targetUrl = await ensureActiveUrl(next);
      if (mainWindow && !mainWindow.isDestroyed()) {
        await mainWindow.loadURL(targetUrl);
      }
    }
    return {
      config: next,
      activeUrl: currentActiveUrl,
      reloaded: urlChanged,
      needsServerSetup,
      lastLoadError,
    };
  });

  ipcMain.handle("desktop:check-updates", async () => {
    const config = configStore.load(getDisplays());
    if (app.isPackaged) {
      const bridge = await initAutoUpdater(configStore);
      if (bridge) {
        return bridge.checkForUpdates({ silent: false });
      }
    }
    const feedUrl = deriveUpdateFeedUrl(config, currentActiveUrl);
    return checkForUpdates({
      currentVersion: APP_VERSION,
      feedUrl,
      platformKey: currentPlatformKey(),
      allowInsecureIntranet: config.allowInsecureIntranetUpdate !== false,
      silentOnNetworkError: true,
    });
  });

  ipcMain.handle("desktop:download-update", async (_event, artifact) => {
    if (app.isPackaged && autoUpdaterBridge && (!artifact || artifact.managedByElectronUpdater)) {
      return autoUpdaterBridge.downloadUpdate();
    }
    const config = configStore.load(getDisplays());
    const destDir = path.join(app.getPath("userData"), "updates");
    const result = await downloadAndVerifyUpdate({
      artifact,
      destDir,
      allowInsecureIntranet: config.allowInsecureIntranetUpdate,
    });
    verifiedUpdatePaths.add(path.resolve(result.filePath));
    return result;
  });

  ipcMain.handle("desktop:install-update", async (_event, filePath) => {
    const resolved = path.resolve(String(filePath || ""));
    if (!verifiedUpdatePaths.has(resolved) || !fs.existsSync(resolved)) {
      throw new Error("拒绝安装：安装包未通过本次完整性校验或文件不存在");
    }
    const openErr = await shell.openPath(resolved);
    if (openErr) {
      shell.showItemInFolder(resolved);
      return { opened: false, revealedInFolder: true, filePath: resolved, note: openErr };
    }
    return { opened: true, revealedInFolder: false, filePath: resolved };
  });

  ipcMain.handle("desktop:quit-and-install", async () => {
    if (autoUpdaterBridge) {
      isQuitting = true;
      return autoUpdaterBridge.quitAndInstall();
    }
    return { restarting: false, note: "当前为非打包开发模式，请通过已下载安装包完成升级" };
  });

  ipcMain.handle("desktop:open-plaza", () => {
    emitNavigate({ action: "open-plaza" });
    return { ok: true };
  });

  ipcMain.handle("desktop:pick-bot-package", async () => {
    return pickAndReadBotPackage();
  });
}

app.on("open-file", async (event, filePath) => {
  event.preventDefault();
  if (!filePath.toLowerCase().endsWith(".agentscope-bot.json")) return;
  if (mainWindow && !mainWindow.isDestroyed()) {
    try {
      const data = await readBotPackageFile(filePath);
      emitNavigate({ action: "import-bot-package", ...data });
    } catch (err) {
      console.warn("[desktop] open-file failed:", err?.message || err);
    }
  } else {
    pendingPackageFile = filePath;
  }
});

app.on("second-instance", async (_event, argv) => {
  if (mainWindow) {
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
  }
  const pkgPath = findBotPackageArg(argv);
  if (pkgPath) {
    try {
      const data = await readBotPackageFile(pkgPath);
      emitNavigate({ action: "import-bot-package", ...data });
    } catch (err) {
      console.warn("[desktop] second-instance package load failed:", err?.message || err);
    }
  }
});

app.on("before-quit", async () => {
  isQuitting = true;
  if (embeddedServer) {
    const srv = embeddedServer;
    embeddedServer = null;
    await srv.close().catch(() => {});
  }
});

app.on("window-all-closed", () => {
  if (process.platform !== "darwin") {
    app.quit();
  }
});

app.whenReady().then(async () => {
  app.setName(APP_DISPLAY_NAME);
  const configStore = getConfigStore();
  registerIpc(configStore);
  createTray(configStore);
  await createMainWindow(configStore);
});
