import { app, Menu, type MenuItemConstructorOptions } from "electron";

import type { DesktopMessages } from "./messages";

/** Native menu: standard editing/zoom roles plus settings, update and instance switching. */
export function installApplicationMenu(options: {
  messages: DesktopMessages;
  checkForUpdates: () => void;
  openSettings: () => void;
  changeServer: () => void;
  toggleLiveStage: () => void;
}): void {
  const { messages } = options;
  const isMac = process.platform === "darwin";
  const template: MenuItemConstructorOptions[] = [];

  if (isMac) {
    template.push({
      label: app.name,
      submenu: [
        { role: "about" },
        { label: messages.checkUpdates, click: options.checkForUpdates },
        { label: messages.settings, accelerator: "CmdOrCtrl+,", click: options.openSettings },
        { type: "separator" },
        { role: "services" },
        { type: "separator" },
        { role: "hide" },
        { role: "hideOthers" },
        { role: "unhide" },
        { type: "separator" },
        { role: "quit" },
      ],
    });
  }

  template.push(
    {
      label: messages.fileMenu,
      submenu: [
        ...(isMac
          ? []
          : [{ label: messages.settings, accelerator: "CmdOrCtrl+,", click: options.openSettings }] as MenuItemConstructorOptions[]),
        ...(isMac ? [] : [{ type: "separator" }] as MenuItemConstructorOptions[]),
        { label: messages.changeServer, click: options.changeServer },
        { type: "separator" },
        isMac ? { role: "close" } : { role: "quit" },
      ],
    },
    { role: "editMenu" },
    {
      label: messages.viewMenu,
      submenu: [
        { label: messages.liveStage, accelerator: "CmdOrCtrl+Shift+L", click: options.toggleLiveStage },
        { type: "separator" },
        { role: "reload" },
        ...(app.isPackaged ? [] : [{ role: "forceReload" }, { role: "toggleDevTools" }] as MenuItemConstructorOptions[]),
        { type: "separator" },
        { role: "resetZoom" },
        { role: "zoomIn" },
        { role: "zoomOut" },
        { type: "separator" },
        { role: "togglefullscreen" },
      ],
    },
    { role: "windowMenu" },
  );

  if (!isMac) {
    template.push({
      label: messages.helpMenu,
      submenu: [
        { label: messages.checkUpdates, click: options.checkForUpdates },
        { label: messages.changeServer, click: options.changeServer },
      ],
    });
  }

  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}
