import { contextBridge, ipcRenderer } from "electron";

contextBridge.exposeInMainWorld("harnessDesktop", {
  isDesktop: true,
  getInfo: () => ipcRenderer.invoke("desktop:get-info"),
  getConfig: () => ipcRenderer.invoke("desktop:get-config"),
  saveConfig: (patch) => ipcRenderer.invoke("desktop:save-config", patch),
  checkForUpdates: () => ipcRenderer.invoke("desktop:check-updates"),
  downloadUpdate: (artifact) => ipcRenderer.invoke("desktop:download-update", artifact),
  installDownloadedUpdate: (filePath) => ipcRenderer.invoke("desktop:install-update", filePath),
  quitAndInstall: () => ipcRenderer.invoke("desktop:quit-and-install"),
  openBotPlaza: () => ipcRenderer.invoke("desktop:open-plaza"),
  pickAndReadBotPackage: () => ipcRenderer.invoke("desktop:pick-bot-package"),
  onNavigate: (callback) => {
    if (typeof callback !== "function") return () => {};
    const listener = (_event, payload) => callback(payload);
    ipcRenderer.on("desktop:navigate", listener);
    return () => {
      ipcRenderer.removeListener("desktop:navigate", listener);
    };
  },
  onUpdateStatus: (callback) => {
    if (typeof callback !== "function") return () => {};
    const listener = (_event, payload) => callback(payload);
    ipcRenderer.on("desktop:update-status", listener);
    return () => {
      ipcRenderer.removeListener("desktop:update-status", listener);
    };
  },
});
